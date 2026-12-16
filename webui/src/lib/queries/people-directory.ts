import { getAllPeople, searchPerson } from '@immich/sdk';

const headers = { 'X-Unimich-People-Visibility': 'regular' };

export function getDirectoryPeople(params: Parameters<typeof getAllPeople>[0]) {
  return getAllPeople({ ...params, withHidden: false }, { headers });
}
export function searchDirectoryPeople(params: Parameters<typeof searchPerson>[0], options?: { signal: AbortSignal }) {
  return searchPerson({ ...params, withHidden: false }, { headers, ...options });
}

export function getManagedPeople(hiddenOnly: boolean, page = 1) {
  return hiddenOnly
    ? getAllPeople({ withHidden: true, isHidden: true, page })
    : getAllPeople({ withHidden: true, page }, { headers });
}
