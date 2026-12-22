// Tile colours for the Temperature and Voltage overlays. Yellow and red sit at
// the warning limits in internal/wall/state.go.
type Stop = [value: number, hue: number]

const TEMP: Stop[] = [[20, 215], [35, 135], [45, 48], [60, 2]] // °C
const VOLT: Stop[] = [[-0.5, 2], [-0.3, 48], [0, 135], [0.3, 215]] // V from the wall's median

function hue(stops: Stop[], v: number) {
  if (v <= stops[0][0]) return stops[0][1]
  for (let i = 1; i < stops.length; i++) {
    const [a, ha] = stops[i - 1]
    const [b, hb] = stops[i]
    if (v <= b) return ha + (hb - ha) * (v - a) / (b - a)
  }
  return stops[stops.length - 1][1]
}

// Dark enough for white text on every hue.
const fill = (h: number) => `hsl(${h.toFixed(0)} 48% 27%)`

export const tempColor = (t: number) => fill(hue(TEMP, t))
export const voltColor = (v: number, median: number) => fill(hue(VOLT, v - median))

export function median(values: number[]) {
  const v = [...values].sort((a, b) => a - b)
  return v.length ? v[Math.floor(v.length / 2)] : null
}

function gradient(stops: Stop[]) {
  const lo = stops[0][0]
  const span = stops[stops.length - 1][0] - lo
  const at = Array.from({ length: 13 }, (_, i) => fill(hue(stops, lo + span * i / 12)))
  return `linear-gradient(90deg, ${at.join(', ')})`
}

export const tempLegend = { lo: '20°', hi: '60°', bar: gradient(TEMP) }
export const voltLegend = (m: number) => ({ lo: (m - 0.5).toFixed(1), hi: `${(m + 0.3).toFixed(1)} V`, bar: gradient(VOLT) })
