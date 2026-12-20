// A step is a position in one deterministic ordering of the saved graph.
// The graph is fixed, but the inspector only sees revealed records and links.
export function timelineFrame(steps, count) {
  if (!Number.isInteger(count) || count < 1 || count > steps.length) throw Error('Invalid timeline step');
  const shown = steps.slice(0,count);
  const lengths = [];
  for (const {lane,index} of shown) lengths[lane] = index+1;
  const visible = point => point != null && point.index >= 0 && point.index < lengths[point.lane];
  function links(step) {
    return visible(step) ? step.links.filter(to => visible(to) && (!to.requires || visible(to.requires))) : [];
  }
  return {shown,lengths,visible,links};
}
