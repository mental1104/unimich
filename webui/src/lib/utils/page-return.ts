import { afterNavigate, goto, snapshot } from '$app/navigation';

// 只回退本标签页中已知的站内来源。直接打开的链接没有来源，用父页替换详情。
export function pageReturn(fallback: () => string, id = 'page-return') {
  let hasSource = false;
  snapshot({
    id,
    capture: () => hasSource,
    restore: (value) => {
      hasSource = value;
    },
  });
  afterNavigate(({ from, to, type, shallow }) => {
    if (shallow || type === 'popstate' || type === 'enter') return;
    if (from?.route.id && from.route.id !== to?.route.id) hasSource = true;
  });
  return async () => {
    if (hasSource) history.back();
    else await goto(fallback(), { replace: true });
  };
}
