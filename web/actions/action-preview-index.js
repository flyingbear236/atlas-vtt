// Build once per immutable character snapshot. Duplicate action IDs are
// intentional when several item instances grant the same action.
const indices = new WeakMap();

function indexFor(snapshot) {
  let index = indices.get(snapshot);
  if (index) return index;
  index = new Map();
  for (const preview of snapshot.actionPreviews || []) {
    let group = index.get(preview.actionId);
    if (!group) {
      group = {all: [], sources: new Map()};
      index.set(preview.actionId, group);
    }
    group.all.push(preview);
    const source = preview.sourceId || '';
    if (!group.sources.has(source)) group.sources.set(source, preview);
  }
  indices.set(snapshot, index);
  return index;
}

export function actionFormulaPreviews(snapshot, actionId) {
  return indexFor(snapshot).get(actionId)?.all || [];
}

export function actionPreviewForSource(snapshot, actionId, sourceId = '') {
  return indexFor(snapshot).get(actionId)?.sources.get(sourceId || '');
}

// Conditional decisions and the target's unresolved checks belong to live progress.
export function hasVariableRollMode(phase) {
  return phase.notes?.includes('Режим броска зависит от контекста и выбранной цели');
}

export function visibleActionPhases(phases = []) {
  return phases.filter(phase => phase.kind !== 'target' &&
    !(phase.conditional && (phase.kind === 'choice' || phase.kind === 'call' ||
      phase.kind === 'roll' && !phase.formula && !phase.parts?.length)));
}
