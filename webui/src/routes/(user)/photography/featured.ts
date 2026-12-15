import { readFramingPage, type Topic } from '#lib/queries/framing.query.ts';
import { queryOptions } from '@tanstack/svelte-query';

export function featured(owner: string, topic: Topic) {
  return queryOptions({
    queryKey: ['photography-featured', owner, topic],
    queryFn: ({ signal }) => readFramingPage(topic, 'featured', 0, signal, 8),
    retry: false,
    gcTime: 0,
  });
}
