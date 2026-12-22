import type { wall } from '../../wailsjs/go/models'

// What one gigabit port can carry at 60 Hz, 8 bit, in pixels.
export const PORT_PIXELS = 655360
export const MAX_SIDE = 64

export type Corner = 'tl' | 'tr' | 'bl' | 'br'

// The colours of the ports in the cabling view; they repeat after 10.
const fills = ['#243140', '#30283C', '#20362C', '#3B2B22', '#3A2430', '#1F3639', '#35341F', '#282C44', '#2B3820', '#382A38']
const tints = ['#8FB3D9', '#B89AD6', '#8CC7A8', '#D9A88F', '#D98FAE', '#86C5CC', '#CFC77F', '#9AA3E0', '#A9CC7F', '#CFA0CB'] // on small marks
export const portFill = (port: number) => fills[(port - 1) % fills.length]
export const portTint = (port: number) => tints[(port - 1) % tints.length]

const wallKey = (s: wall.State) =>
  s.cards.length + ' ' + s.width + ' ' + s.cards.map((c) => `${c.port}.${c.card}@${c.x},${c.y}`).join(' ')

// Draft is the layout being edited. The wall gets it on Apply.
class Draft {
  cols = $state(0)
  rows = $state(0)
  cabW = $state(128)
  cabH = $state(128)
  // Per port, its cabinets in cabling order, as row * cols + column.
  paths = $state.raw<number[][]>([])
  port = $state(1)
  drawing = $state(false)
  #base = $state('')
  #wall = ''

  #text = $derived(`${this.cols} ${JSON.stringify(this.paths)} ${this.rows}`)
  dirty = $derived(this.#text !== this.#base)

  // The port and number of every cabinet that has one.
  slots = $derived(new Map(this.paths.flatMap((p, i) => p.map((cell, n) => [cell, { port: i + 1, card: n + 1 }] as const))))
  free = $derived(this.cols * this.rows - this.slots.size)

  load(s: wall.State) {
    const like = s.cards.find((c) => c.health !== 'missing') ?? s.cards[0]
    if (!like) return
    this.cabW = like.w
    this.cabH = like.h
    this.cols = Math.max(1, Math.round(s.width / like.w))
    this.rows = Math.max(1, Math.round(s.height / like.h))
    const paths: number[][] = Array.from({ length: s.ports }, () => [])
    for (const c of s.cards) paths[c.port - 1]?.push(Math.round(c.y / like.h) * this.cols + Math.round(c.x / like.w))
    this.paths = paths
    this.port = Math.max(1, Math.min(this.port, s.ports))
    this.drawing = false
    this.#base = this.#text
    this.#wall = wallKey(s)
  }

  // follow picks up a layout that changed on the wall, unless that would lose
  // edits.
  follow(s: wall.State) {
    if (wallKey(s) !== this.#wall && !this.dirty) this.load(s)
  }

  resize(cols: number, rows: number) {
    const old = this.cols
    this.paths = this.paths.map((p) => p
      .map((cell) => [Math.floor(cell / old), cell % old])
      .filter(([r, c]) => r < rows && c < cols)
      .map(([r, c]) => r * cols + c))
    this.cols = cols
    this.rows = rows
  }

  #set(path: number[]) {
    this.paths = this.paths.map((p, i) => (i === this.port - 1 ? path : p.filter((c) => !path.includes(c))))
  }
  get path() { return this.paths[this.port - 1] ?? [] }

  // start cables the port's cabinets back and forth in rows, from a corner.
  // A port without cabinets takes all the free ones.
  start(corner: Corner) {
    const cells = this.path.length ? [...this.path]
      : Array.from({ length: this.cols * this.rows }, (_, i) => i).filter((i) => !this.slots.has(i))
    const byRow = new Map<number, number[]>()
    for (const cell of cells.sort((a, b) => a - b)) {
      const r = Math.floor(cell / this.cols)
      byRow.set(r, [...(byRow.get(r) ?? []), cell])
    }
    const rows = [...byRow.values()]
    if (corner[0] === 'b') rows.reverse()
    this.#set(rows.flatMap((row, i) => ((i % 2 === 0) === (corner[1] === 'l') ? row : row.reverse())))
  }
  clear() { this.#set([]) }

  // press begins a stroke: on one of the port's own cabinets the cable is cut
  // back to it, on another one it is extended there.
  press(cell: number) {
    const at = this.path.indexOf(cell)
    this.#set(at >= 0 ? this.path.slice(0, at + 1) : [...this.path, cell])
  }
  // draw extends the stroke; going back undoes it.
  draw(cell: number) {
    const p = this.path
    if (cell === p.at(-2)) this.#set(p.slice(0, -1))
    else if (!p.includes(cell)) this.#set([...p, cell])
  }

  // problem is why the layout can't be sent, or ''.
  problem(s: wall.State) {
    if (this.free) return this.free === 1 ? '1 cabinet has no port' : `${this.free} cabinets have no port`
    for (let i = 0; i < this.paths.length; i++) {
      const wired = Math.max(0, ...s.cards.filter((c) => c.port === i + 1 && c.health !== 'missing').map((c) => c.card))
      if (wired > this.paths[i].length) return `Port ${i + 1} has ${wired} cards connected, the layout has ${this.paths[i].length}`
    }
    return ''
  }

  get grid() {
    return Array.from({ length: this.rows }, (_, r) =>
      Array.from({ length: this.cols }, (_, c) => this.slots.get(r * this.cols + c)!))
  }
}

export const draft = new Draft()
