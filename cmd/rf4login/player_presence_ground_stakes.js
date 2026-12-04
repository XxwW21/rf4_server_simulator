function initializePresenceGroundStakes(klass, core, unity, visual) {
  const load = visual.engine('ResourcesAPIInternal::Load', 'pointer', ['pointer', 'pointer']);
  const gameObject = visual.typeOf(klass(core, 'UnityEngine', 'GameObject'));
  let prefab, handle, nextLoad = 0;

  function createDisplay(now) {
    if (!prefab || !unity.alive(prefab)) {
      if (now < nextLoad) return null;
      nextLoad = now + 1000;
      if (handle) unity.release(handle);
      handle = null;
      // One stock prefab contains both front/back stakes and their LODs.
      prefab = load(visual.localString('accessories/prefab_rogatulya_01'), gameObject);
      if (prefab.isNull()) return null;
      handle = unity.retain(prefab);
    }
    return visual.cloneDisplay(prefab, null, 'Remote ground rod support', undefined, now);
  }

  return { createDisplay };
}
