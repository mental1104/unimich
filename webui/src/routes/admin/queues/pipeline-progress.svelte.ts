import { onMount } from 'svelte';

/** 轮询只读状态，手动命令与读取互斥。失败后保留上次结果并标记过期。 */
export function watchProgress<T, C>(request: (command?: C) => Promise<T>) {
  let data = $state.raw<T>();
  let busy = $state(false);
  let stale = $state(false);
  async function refresh(command?: C) {
    if (busy) return;
    busy = true;
    try {
      data = await request(command);
      stale = false;
    } catch {
      stale = true;
    } finally {
      busy = false;
    }
  }
  onMount(() => {
    void refresh();
    const timer = setInterval(() => void refresh(), 6000);
    return () => clearInterval(timer);
  });
  return {
    get data() {
      return data;
    },
    get busy() {
      return busy;
    },
    get stale() {
      return stale;
    },
    refresh,
  };
}
