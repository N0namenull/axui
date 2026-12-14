// Localized display formatting for the panel.

// Format bits per second as a unitless Mbps chart value.
export function mbit(bps: number): string {
  const v = bps / 1e6
  return v >= 10 ? v.toFixed(0) : v.toFixed(1)
}
