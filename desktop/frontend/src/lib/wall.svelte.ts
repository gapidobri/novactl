import * as App from '../../wailsjs/go/main/App'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import type { wall } from '../../wailsjs/go/models'

export type Overlay = 'status' | 'temp' | 'volt' | 'id'

export const ui = $state({
  overlay: 'status' as Overlay,
  selected: '', // card id
  cards: true,
})

class Live {
  state = $state.raw<wall.State | null>(null)
  history = $state.raw<wall.History | null>(null)
}
export const wallState = new Live()

let running = false
let again = false

// refresh fetches the newest state; calls made meanwhile are folded into one.
export async function refresh() {
  if (running) {
    again = true
    return
  }
  running = true
  try {
    do {
      again = false
      const o = ui.overlay
      const [s, h] = await Promise.all([App.State(), o === 'temp' || o === 'volt' ? App.History(o) : null])
      wallState.state = s
      wallState.history = h
    } while (again)
  } finally {
    running = false
  }
}

export function start() {
  const off = EventsOn('changed', refresh)
  refresh()
  return off
}

// Failed commands are already in the log.
const quiet = (p: Promise<unknown>) => { p.catch(() => {}).finally(refresh) }
export const setBrightness = (percent: number, msPerPercent: number) => quiet(App.SetBrightness(percent, msPerPercent))
export const setScreen = (mode: string) => quiet(App.SetScreen(mode))
export const save = () => quiet(App.Save())
export const rescan = () => quiet(App.Rescan())
export const pick = (id: string) => quiet(App.Pick(id))

export const cardId = (c: wall.Card) => `${c.port}.${String(c.card).padStart(2, '0')}`
export const temp = (c: wall.Card) => (c.temperature == null ? '' : c.temperature.toFixed(1) + '°')
export const volt = (c: wall.Card) => (c.voltage == null ? '' : c.voltage.toFixed(1) + ' V')

export const healthText: Record<string, string> = {
  unknown: '', ok: 'ok', warm: 'warm', hot: 'hot', low: 'low voltage', missing: 'no reply',
}
export const healthClass = (h: string) =>
  h === 'missing' || h === 'hot' ? 'err' : h === 'warm' || h === 'low' ? 'warn' : ''
