import { authManager } from '#lib/managers/auth-manager.svelte.ts';
import { localizedLocationManager } from '#lib/managers/localized-location-manager.svelte.ts';
import { getBoundaries, getCounties, getLandmarks } from '#lib/queries/offline-places.query.ts';
import { lang } from '#lib/stores/preferences.store.ts';
import { boundaryLookup } from '#lib/utils/city-coverage.ts';
import {
  CountyCatalog,
  LandmarkCatalog,
  combine,
  hasCoordinates,
  personalMatch,
  placeLabel,
  readPersonal,
  searchable,
  type County,
  type PersonalPlace,
  type PlaceContext,
  type PlaceLabel,
  type Position,
} from '#lib/utils/offline-places.ts';
import { SvelteMap } from 'svelte/reactivity';
import { fromStore } from 'svelte/store';
import { browser } from '$app/env';

const language = fromStore(lang);
const accountKey = () =>
  authManager.authenticated && !authManager.isSharedLink ? 'unimich.places.v1.' + authManager.user.id : undefined;
const chinese = () => language.current.startsWith('zh');

class OfflinePlaces {
  private counties = $state.raw<CountyCatalog>();
  private landmarks = $state.raw<LandmarkCatalog>();
  private readonly provinces = new SvelteMap<string, (p: Position) => string | undefined>();
  private readonly loading = new Set<string>();
  private catalog?: Promise<void>;
  private owner = $state<string>();
  private saved = $state.raw<PersonalPlace[]>([]);
  private personal = $derived(this.owner && this.owner === accountKey() ? this.saved : []);
  private index = $derived(
    searchable(
      chinese() ? (this.counties?.items ?? []) : [],
      chinese() ? (this.landmarks?.items ?? []) : [],
      this.personal,
    ),
  );

  get account() {
    return accountKey();
  }
  private read() {
    const owner = accountKey();
    if (!owner) return;
    this.owner = owner;
    try {
      this.saved = readPersonal(localStorage.getItem(owner));
    } catch {
      this.saved = [];
    }
  }
  async load() {
    if (!browser) return;
    this.read();
    if (!authManager.isSharedLink) void localizedLocationManager.load();
    if (!chinese()) return;
    // 资源可独立降级。已下载的区划不会因兴趣点数据暂不可用而失效。
    this.catalog ??= Promise.allSettled([
      getCounties().then((rows) => {
        this.counties = new CountyCatalog(rows);
      }),
      Promise.allSettled([getLandmarks(false), getLandmarks(true)]).then((results) => {
        const rows = results.flatMap((result) => (result.status === 'fulfilled' ? result.value : []));
        this.landmarks = new LandmarkCatalog(rows);
      }),
    ]).then(() => {});
    return this.catalog;
  }

  private ensureBoundary(code: string) {
    if (this.loading.has(code)) return;
    this.loading.add(code);
    void getBoundaries(code)
      .then((data) => {
        const lookup = boundaryLookup(data);
        const codes = data.features.map((f) => f.properties.code);
        this.provinces.set(code, (p) => codes[lookup(p.longitude, p.latitude)]);
      })
      .catch(() => {
        /* 不使用矩形包围框推断区县。 */
      })
      .finally(() => this.loading.delete(code));
  }
  private countyAt(p: Position): County | undefined {
    const catalog = this.counties;
    if (!catalog) return;
    const regions = new Set(catalog.candidates(p).map((c) => c.code.slice(0, 2)));
    for (const code of regions) {
      const find = this.provinces.get(code);
      if (!find) {
        this.ensureBoundary(code);
        continue;
      }
      const id = find(p);
      if (id) return catalog.byCode.get(id);
    }
  }

  personalAt(point: Position) {
    return personalMatch(point, this.personal);
  }

  administrative(point: Position) {
    const county = chinese() ? this.countyAt(point) : undefined;
    return county ? combine(county.province, county.city, county.name) : '';
  }

  // 个人地点只写本机本账号。保存时重新读取，避免另一个标签页添加的地点被覆盖。
  save(owner: string, old: PersonalPlace | undefined, next?: PersonalPlace) {
    if (!owner || owner !== accountKey()) throw new Error('Account changed');
    const current = readPersonal(localStorage.getItem(owner));
    if (old) {
      const i = current.findIndex(
        (p) =>
          p.latitude === old.latitude &&
          p.longitude === old.longitude &&
          p.name === old.name &&
          p.radius === old.radius,
      );
      if (i === -1) throw new Error('Place changed');
      current.splice(i, 1);
    }
    if (next) {
      if (readPersonal(JSON.stringify([next])).length !== 1) throw new Error('Invalid place');
      current.unshift(next);
    }
    localStorage.setItem(owner, JSON.stringify(current));
    this.owner = owner;
    this.saved = current;
  }

  describe(input: PlaceContext, privateAllowed: boolean): PlaceLabel {
    const format = localizedLocationManager.formatter();
    const fallback = [
      format('city', input.city, input),
      format('state', input.state, input),
      format('country', input.country),
    ];
    if (!hasCoordinates(input)) return placeLabel(undefined, undefined, fallback);
    const own = privateAllowed ? this.personalAt(input) : undefined;
    const county = chinese() ? this.countyAt(input) : undefined;
    if (own || !county) return placeLabel(own?.name, county, fallback);
    const nearby = this.landmarks?.nearby(input, (p) => this.countyAt(p)?.code === county.code);
    return placeLabel(nearby ? nearby.name + '附近' : undefined, county, fallback);
  }

  search(query: string, limit = 6) {
    if (!query.trim()) return [];
    return this.index(query, limit).map((choice) => {
      if (choice.kind === 'county') return choice;
      return { ...choice, subtitle: this.administrative(choice) || choice.subtitle };
    });
  }
}
export const offlinePlaces = new OfflinePlaces();
