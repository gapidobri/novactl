import * as App from '../../wailsjs/go/main/App'
import { EventsOn } from '../../wailsjs/runtime/runtime'
import type { wall } from '../../wailsjs/go/models'

export type Overlay = 'status' | 'temp' | 'volt' | 'id'

export const ui = $state({
  overlay: 'status' as Overlay,
  selected: '', // card id
  cards: true,
  tab: 'layout' as 'layout' | 'processor' | 'cabinets', // of Configuration mode
  error: '', // of the last command, if it failed
})

class Live {
  state = $state.raw<wall.State | null>(null)
  history = $state.raw<wall.History | null>(null)
  level = $state<number | null>(null) // brightness on its way, during a fade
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
  const offs = [EventsOn('changed', refresh), EventsOn('level', (p: number) => (wallState.level = p))]
  refresh()
  return () => offs.forEach((off) => off())
}

// quiet waits for a command and the state after it, and reports whether it
// worked. The reason is in ui.error and in the log.
async function quiet(p: Promise<unknown>) {
  let ok = true
  try {
    await p
    ui.error = ''
  } catch (e) {
    ok = false
    const text = String(e)
    ui.error = text.charAt(0).toUpperCase() + text.slice(1)
  }
  await refresh()
  return ok
}
export const setBrightness = (percent: number, msPerPercent: number) => quiet(App.SetBrightness(percent, msPerPercent))
export const setScreen = (mode: string) => quiet(App.SetScreen(mode))
export const save = () => quiet(App.Save())
export const rescan = () => quiet(App.Rescan())
export const pick = (id: string) => quiet(App.Pick(id))

export const enterConfig = () => quiet(App.EnterConfig())
export const leaveConfig = (how: string) => quiet(App.LeaveConfig(how))
export const setKelvin = (k: number) => quiet(App.SetKelvin(k))
export const setColor = (r: number, g: number, b: number) => quiet(App.SetColor(r, g, b))
export const setLayout = (grid: { port: number, card: number }[][]) => quiet(App.SetLayout(grid))
export const checkCards = (full: boolean) => quiet(App.CheckCards(full))
export const identify = (id: string) => quiet(App.Identify(id))
export const sendConfig = (from: string) => quiet(App.SendConfig(from))
export const openConfig = () => quiet(App.OpenConfig(''))
export const setPattern = (name: string) => quiet(App.SetPattern(name))

export const cardId = (c: wall.Card) => `${c.port}.${String(c.card).padStart(2, '0')}`
// Why a card configuration can't be sent now, or ''.
export function sendProblem(s: wall.State) {
  if (s.phase === 'reading') return 'Reading the wall'
  if (s.phase !== 'connected') return 'Not connected to the controller'
  if (s.screen === 'black' || s.screen === 'freeze') return 'Return the screen to Normal first'
  if (s.pattern !== 'off') return 'Turn the test pattern off first'
  if (s.screen !== 'normal') return "The screen's state can't be read"
  if (s.fading) return 'Wait for the brightness fade'
  return s.cards.some((c) => c.health !== 'missing') ? '' : 'No cabinet replies'
}

// How a card's configuration compares with another one's.
export const compare = (c: wall.Card, like: wall.Card | undefined) =>
  c.health === 'missing' ? 'no reply' : !c.config || !like?.config ? '' : c.config === like.config ? 'matches' : 'differs'

export const temp = (c: wall.Card) => (c.temperature == null ? '' : c.temperature.toFixed(1) + '°')
export const volt = (c: wall.Card) => (c.voltage == null ? '' : c.voltage.toFixed(1) + ' V')

export const healthText: Record<string, string> = {
  unknown: '', ok: 'ok', warm: 'warm', hot: 'hot', low: 'low voltage', missing: 'no reply',
}
export const healthClass = (h: string) =>
  h === 'missing' || h === 'hot' ? 'err' : h === 'warm' || h === 'low' ? 'warn' : ''
