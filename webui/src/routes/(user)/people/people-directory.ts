import type { PersonResponseDto } from '@immich/sdk';

export type PeopleSort = 'recent' | 'custom' | 'similar';

export function peopleSections(
  visiblePeople: PersonResponseDto[],
  headings: Record<string, string> = {},
  headingOrder: string[] = [],
) {
  const groups = new Map<string, PersonResponseDto[]>();
  const ungrouped: PersonResponseDto[] = [];
  for (const person of visiblePeople) {
    const title = headings[person.id] ?? '';
    if (!title) {
      ungrouped.push(person);
      continue;
    }
    const group = groups.get(title);
    if (group) group.push(person);
    else groups.set(title, [person]);
  }
  const titles = [...new Set([...headingOrder.filter((title) => groups.has(title)), ...groups.keys()])];
  return { titles, groups, ungrouped };
}
