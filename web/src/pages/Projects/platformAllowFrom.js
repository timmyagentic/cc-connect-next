export function buildPlatformAllowFromGroups(platformConfigs) {
  const list = Array.isArray(platformConfigs) ? platformConfigs : [];
  const groups = [];
  const byKey = new Map();

  for (const pc of list) {
    const rawType = typeof pc?.type === 'string' ? pc.type.trim() : '';
    if (!rawType) continue;
    const key = rawType.toLowerCase();
    const allowFrom = typeof pc?.allow_from === 'string' ? pc.allow_from : '';
    let group = byKey.get(key);
    if (!group) {
      group = {
        type: rawType,
        entries: [],
      };
      byKey.set(key, group);
      groups.push(group);
    }
    group.entries.push({
      index: group.entries.length + 1,
      allowFrom,
    });
  }

  return groups.map((group) => {
    const first = group.entries[0]?.allowFrom.trim() ?? '';
    const conflicting = group.entries.some((entry) => entry.allowFrom.trim() !== first);
    return {
      type: group.type,
      count: group.entries.length,
      editable: !conflicting,
      conflicting,
      initialValue: conflicting ? '' : (group.entries[0]?.allowFrom ?? ''),
      entries: group.entries,
    };
  });
}

export function buildDirtyPlatformAllowFromPatch(groups, editedValues) {
  const list = Array.isArray(groups) ? groups : [];
  const edited = editedValues && typeof editedValues === 'object' ? editedValues : {};
  const patch = {};
  let hasChanges = false;

  for (const group of list) {
    if (!group?.editable || !group.type) continue;
    if (!Object.prototype.hasOwnProperty.call(edited, group.type)) continue;
    const nextValue = typeof edited[group.type] === 'string' ? edited[group.type] : '';
    if (nextValue.trim() !== String(group.initialValue ?? '').trim()) {
      patch[group.type] = nextValue;
      hasChanges = true;
    }
  }

  return hasChanges ? patch : undefined;
}
