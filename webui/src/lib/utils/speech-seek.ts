let pending: { id: string; seconds: number; expires: number } | undefined;
export function requestSpeechSeek(id: string, ms: number) {
  pending = { id, seconds: ms / 1000, expires: Date.now() + 30_000 };
}
export function takeSpeechSeek(id: string) {
  const target = pending;
  pending = undefined;
  if (target?.id === id && target.expires > Date.now()) return target.seconds;
}
