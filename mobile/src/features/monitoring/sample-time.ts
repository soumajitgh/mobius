/** A chart is spaced by time, even when gaps or downsampling make the samples irregular. */
export function nearestSample(timestamps: readonly number[], ratio: number) {
  if (!timestamps.length) return null;
  let low = 0;
  let high = timestamps.length - 1;
  const target = timestamps[0] + ratio * (timestamps[high] - timestamps[0]);
  while (low < high) {
    const mid = Math.floor((low + high) / 2);
    if (timestamps[mid] < target) low = mid + 1;
    else high = mid;
  }
  if (low > 0 && target - timestamps[low - 1] < timestamps[low] - target)
    return low - 1;
  return low;
}
