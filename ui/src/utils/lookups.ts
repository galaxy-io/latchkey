export const createIndexer = <T>(readKey: (item: T) => string) => {
  const cache = new WeakMap<readonly T[], Map<string, T>>();
  return (items: readonly T[]): Map<string, T> => {
    const cached = cache.get(items);
    if (cached) return cached;
    const index = new Map(items.map((item) => [readKey(item), item]));
    cache.set(items, index);
    return index;
  };
};
