// Latest sends values one at a time. Values that arrive while one is being
// sent replace each other, so a slider never builds up a queue.
export class Latest<T> {
  pending = $state.raw<T | null>(null)
  #busy = false

  constructor(private write: (v: T) => Promise<unknown>) {}

  async send(v: T) {
    this.pending = v
    if (this.#busy) return
    this.#busy = true
    let sent: T | null = null
    while (this.pending !== null && this.pending !== sent) {
      sent = this.pending
      await this.write(sent)
    }
    this.#busy = false
    this.pending = null
  }
}
