import { getBaseUrl } from '@immich/sdk';
import { queryOptions } from '@tanstack/svelte-query';

export type SpeechStatus = {
  generatedAt: string;
  total: number;
  subtitles: number;
  noAudio: number;
  noSpeech: number;
  uncertain: number;
  failed: number;
  nas: number;
  gpu: number;
  running: boolean;
};

export const speechKey = ['video-speech'] as const;
export const getSpeechQuery = () =>
  queryOptions({
    queryKey: speechKey,
    queryFn: async ({ signal }): Promise<SpeechStatus> => {
      const response = await fetch(getBaseUrl() + '/admin/fork/video-speech', {
        credentials: 'include',
        cache: 'no-store',
        signal,
      });
      if (!response.ok) throw new Error('Speech status unavailable');
      return response.json();
    },
    retry: false,
  });

export async function fetchVideoCaptions(
  id: string,
  signal: AbortSignal,
): Promise<import('./unified-search.query.ts').SpeechMatches['cues']> {
  const response = await fetch(getBaseUrl() + '/fork/assets/' + encodeURIComponent(id) + '/captions', {
    credentials: 'include',
    cache: 'no-store',
    signal,
  });
  if (!response.ok) throw new Error('Video captions unavailable');
  return response.json();
}
