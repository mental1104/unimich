import { CookieOptions, Response } from 'express';
import { Duration } from 'luxon';
import { ServerResponse } from 'node:http';
import { Writable } from 'node:stream';
import { CookieResponse } from 'src/dtos/auth.dto.js';
import { ImmichCookie } from 'src/enum.js';

export class ClientDisconnectedError extends Error {}

/**
 * 等待一次已发生背压的写入恢复；响应关闭或出错时拒绝，并只回收本次注册的监听器。
 * @param response write() 已返回 false 的输出；压缩中间件可以将 drain 注册转发至内部流。
 * @returns 输出恢复后完成；原生 HTTP 同时观察 socket，避免已排空但响应 drain 丢失的永久等待。
 */
export const waitForDrain = (response: Writable) =>
  new Promise<void>((resolve, reject) => {
    let drainTarget = response;
    let socket: ServerResponse['socket'] = null;
    let settled = false;
    let socketCheck: ReturnType<typeof setInterval> | undefined;
    /** 从实际注册的发射器清理，不能假定 compression 转发后的 drain 仍属于 response。 */
    const cleanup = () => {
      drainTarget.off('drain', onDrain);
      response.off('close', onClose);
      response.off('error', onError);
      socket?.off('drain', onSocketDrain);
      clearInterval(socketCheck);
    };

    /** 手动实现一次性完成，使清理作用于 on() 返回的真实压缩流。 */
    const onDrain = () => {
      if (settled) return;
      settled = true;
      cleanup();
      resolve();
    };

    /** 客户端断开不能继续等一个不会到达的 drain。 */
    const onClose = () => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(new ClientDisconnectedError());
    };

    /** @param error 输出本身报告的错误，不将其改写成普通断开。 */
    const onError = (error: Error) => {
      if (settled) return;
      settled = true;
      cleanup();
      reject(error);
    };

    /** 只在整个原生响应和底层 socket 都已排空时恢复；不把其他排队响应的 socket 事件当成功。 */
    const onSocketDrain = () => {
      if (settled) return;
      if (response.destroyed || response.writableEnded || socket?.destroyed) {
        onClose();
        return;
      }
      if (socket && response.writableLength === 0 && socket.writableLength === 0 && !socket.writableNeedDrain) {
        onDrain();
      }
    };

    response.once('close', onClose);
    response.once('error', onError);
    // EventEmitter.once() 固定返回原 response；compression.on('drain') 才返回实际压缩器。
    drainTarget = response.on('drain', onDrain);

    // 原生 ServerResponse 可能留下 needDrain=true，但 socket 已排空且不再产生响应 drain。
    // 只在未转发至压缩器时观察实际 socket；压缩输入仍必须等待压缩器自己的背压恢复。
    if (!settled && drainTarget === response && response instanceof ServerResponse) {
      socket = response.socket;
      if (socket) {
        socket.on('drain', onSocketDrain);
        // 实测可同时缺失响应/底层通知；低频复核公开缓冲状态，关闭/错误/成功均回收定时器。
        socketCheck = setInterval(onSocketDrain, 25);
        socketCheck.unref();
      }
    }

    // 关闭事件可能早于注册；此路径也必须移除刚注册到压缩器上的回调。
    if (response.destroyed || response.writableEnded || socket?.destroyed) {
      onClose();
    } else {
      // 注册前已完成的写入没有下一次 drain；依据公开缓冲状态完成，不改写任何内部标记。
      onSocketDrain();
    }
  });

export const respondWithCookie = <T>(res: Response, body: T, { isSecure, values }: CookieResponse) => {
  const defaults: CookieOptions = {
    path: '/',
    sameSite: 'lax',
    httpOnly: true,
    secure: isSecure,
    maxAge: Duration.fromObject({ days: 400 }).toMillis(),
  };

  const cookieOptions: Record<ImmichCookie, CookieOptions> = {
    [ImmichCookie.AuthType]: defaults,
    [ImmichCookie.AccessToken]: defaults,
    [ImmichCookie.MaintenanceToken]: { ...defaults, maxAge: Duration.fromObject({ days: 1 }).toMillis() },
    [ImmichCookie.OAuthState]: defaults,
    [ImmichCookie.OAuthCodeVerifier]: defaults,
    // no httpOnly so that the client can know the auth state
    [ImmichCookie.IsAuthenticated]: { ...defaults, httpOnly: false },
    [ImmichCookie.SharedLinkToken]: { ...defaults, maxAge: Duration.fromObject({ days: 1 }).toMillis() },
  };

  for (const { key, value } of values) {
    if (value === null) {
      continue;
    }
    const options = cookieOptions[key];
    res.cookie(key, value, options);
  }

  return body;
};

export const respondWithoutCookie = <T>(res: Response, body: T, cookies: ImmichCookie[]) => {
  for (const cookie of cookies) {
    res.clearCookie(cookie);
  }

  return body;
};
