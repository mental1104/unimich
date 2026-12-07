import type { Type } from '@nestjs/common';
import { HEADERS_METADATA, PATH_METADATA, SSE_METADATA } from '@nestjs/common/constants';
import {
  ApiExcludeController,
  ApiExcludeEndpoint,
  ApiOkResponse,
  type MediaTypeObject,
  type OpenAPIObject,
  type ResponseObject,
} from '@nestjs/swagger';

/**
 * 在离线生成进程中显式收录已注册但默认不公开文档的端点。
 * @param controllers preview 应用自身已注册的控制器；不可对正在服务请求的应用调用。
 * @returns 无返回值；仅重置 Swagger 排除元数据，不改路由、守卫、权限或处理函数。
 */
export const exposeFullOpenApi = (controllers: readonly Type[]): void => {
  for (const controller of controllers) {
    // 类装饰器追加数组而非覆盖旧值，因此先移除旧排除标记，避免 true 与 false 同时存在。
    Reflect.deleteMetadata('swagger/apiExcludeController', controller);
    ApiExcludeController(false)(controller);
    for (const [name, descriptor] of Object.entries(Object.getOwnPropertyDescriptors(controller.prototype))) {
      if (name !== 'constructor' && typeof descriptor.value === 'function') {
        Reflect.deleteMetadata('swagger/apiExcludeEndpoint', descriptor.value);
        ApiExcludeEndpoint(false)(controller.prototype, name, descriptor);
        const headers = (Reflect.getMetadata(HEADERS_METADATA, descriptor.value) ?? []) as {
          name: string;
          value: string;
        }[];
        const route = Reflect.getMetadata(PATH_METADATA, descriptor.value);
        let mime = Reflect.getMetadata(SSE_METADATA, descriptor.value)
          ? 'text/event-stream'
          : headers.find((header) => header.name.toLowerCase() === 'content-type')?.value;
        if (controller.name === 'MediaAiReviewController' && route === 'snapshot') mime = 'text/html';
        if (controller.name === 'Insta360PreviewController' && route === ':id/video.mp4') mime = 'video/mp4';
        if (controller.name === 'PhotoEditAdviceController' && name === 'file') mime = '*/*';
        if (mime && !mime.includes('json')) {
          const text = mime.startsWith('text/') || mime.includes('mpegurl');
          ApiOkResponse({
            content: { [mime]: { schema: { type: 'string', ...(text ? {} : { format: 'binary' }) } } },
          })(controller.prototype, name, descriptor);
        }
        if (controller.name === 'Insta360PreviewController' && route === ':id/stream/:filename') {
          ApiOkResponse({
            content: {
              'application/vnd.apple.mpegurl': { schema: { type: 'string' } },
              'video/mp2t': { schema: { type: 'string', format: 'binary' } },
            },
          })(controller.prototype, name, descriptor);
        }
      }
    }
  }
};

/**
 * 为完整范围补充来源说明，明确区分动态响应未声明 schema 与无响应正文。
 * @param document 仅由离线完整生成产生的 OpenAPI 对象；原地补充文档扩展。
 * @returns 无返回值；保留已声明的 DTO 与状态码，不虚构动态 JSON 字段。
 */
export const annotateFullOpenApi = (document: OpenAPIObject): void => {
  const methods = new Set(['get', 'post', 'put', 'patch', 'delete', 'head', 'options']);
  for (const [path, item] of Object.entries(document.paths)) {
    if (!path.startsWith('/fork/') && !path.startsWith('/admin/fork/')) continue;
    for (const [method, operation] of Object.entries(item)) {
      if (!methods.has(method) || !operation || typeof operation !== 'object') continue;
      const value = operation as {
        operationId?: string;
        description?: string;
        responses: Record<string, ResponseObject>;
        security?: Record<string, string[]>[];
      };
      if (value.operationId?.startsWith('MediaAiReviewController_')) {
        // 保留通用守卫的认证声明；实际评审数据还需会话，其他认证可仅取得不可用状态。
        Object.assign(value, { 'x-immich-session-required-for-review-data': true });
      }
      for (const [status, response] of Object.entries(value.responses)) {
        if (status === '204' || !status.startsWith('2')) continue;
        const content = response.content as Record<string, MediaTypeObject> | undefined;
        if (!content || Object.values(content).every((entry) => !entry.schema)) {
          Object.assign(response, { 'x-immich-response-schema-incomplete': true });
          response.description = [
            response.description,
            'No static response DTO is declared; consult the controller and service contract.',
          ]
            .filter(Boolean)
            .join(' ');
        }
      }
    }
  }
};
