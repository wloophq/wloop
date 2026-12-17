// What every resize handle shares: the arrows' step and how a size is kept within its bounds.

// RESIZE_STEP is how far an arrow moves a focused handle, in px.
export const RESIZE_STEP = 16;

// Bounds are the least and the most a side may measure; the most wins when the least does not fit in it.
export interface Bounds {
  min: number;
  max: number;
}

export const bounded = (px: number, { min, max }: Bounds): number => Math.min(max, Math.max(min, Math.round(px)));

// stretched is the size chosen as a side drawn at drawn is pulled by px, outward when positive: a pull outward never
// lowers a larger size chosen before, which its room or its content holds back, and no pull at all keeps it.
export function stretched(chosen: number, drawn: number, px: number, b: Bounds): number {
  if (!px) return chosen;
  const to = bounded(drawn + px, b);
  return px > 0 ? Math.max(chosen, to) : to;
}
