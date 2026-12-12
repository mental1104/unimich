import { eventManager } from '#lib/managers/event-manager.svelte.ts';
import type { QueueSnapshot } from '#lib/types.ts';
import { getQueues, type QueueResponseDto } from '@immich/sdk';
import { DateTime } from 'luxon';

export class QueueManager {
  #snapshots = $state<QueueSnapshot[]>([]);
  #queues: QueueResponseDto[] = $derived(this.#snapshots.at(-1)?.snapshot ?? []);

  #timer?: ReturnType<typeof setTimeout>;
  #pending?: Promise<void>;
  loading = $state(false);
  #listenerCount = 0;

  get snapshots() {
    return this.#snapshots;
  }

  get queues() {
    return this.#queues;
  }

  constructor() {
    eventManager.on({
      QueueUpdate: () => this.refresh(false),
    });
  }

  listen() {
    this.#listenerCount++;
    if (this.#listenerCount === 1) void this.refresh(false);
    return () => {
      this.#listenerCount--;
      if (this.#listenerCount === 0) clearTimeout(this.#timer);
    };
  }

  // 等本轮统计结束后再计时。慢查询期间不叠加轮询，显式命令完成后仍取一次新快照。
  async refresh(afterCommand = true): Promise<void> {
    if (this.#pending) {
      await this.#pending;
      if (afterCommand) await this.refresh(false);
      return;
    }
    clearTimeout(this.#timer);
    this.loading = true;
    this.#pending = this.#read();
    try {
      await this.#pending;
    } finally {
      this.#pending = undefined;
      this.loading = false;
      if (this.#listenerCount > 0) this.#timer = setTimeout(() => void this.refresh(false), 3000);
    }
  }

  async #read() {
    const snapshot = await getQueues({ signal: AbortSignal.timeout(60_000) }).catch(() => undefined);
    this.#snapshots = [...this.#snapshots.slice(-29), { timestamp: DateTime.now().toMillis(), snapshot }];
  }
}

export const queueManager = new QueueManager();
