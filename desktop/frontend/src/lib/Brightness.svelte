<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { setBrightness, wallState } from './wall.svelte'

  let { s }: { s: wall.State } = $props()
  const disabled = $derived((s.phase !== 'connected' && s.phase !== 'reading') || s.saving)
  let fade = $state(localStorage.getItem('fade') !== 'off')
  const stored = parseInt(localStorage.getItem('fadeMsPerPercent') ?? '', 10)
  let speed = $state(stored >= 1 && stored <= 1000 ? stored : 20) // ms per percent
  let dragging = $state<number | null>(null) // slider position until it is released
  let sent = $state<number | null>(null) // target the wall hasn't confirmed yet
  let typed = $state<string | null>(null)

  const level = $derived(sent ?? (s.brightness < 0 ? null : s.brightness))
  const shown = $derived(dragging ?? level)
  // What the wall is at right now.
  const actual = $derived(s.brightness < 0 ? null : (s.fading ? wallState.level : null) ?? s.brightness)
  // The slider follows the wall during a fade; the box shows where it is going.
  const position = $derived(dragging ?? (s.fading ? wallState.level : null) ?? (fade ? null : sent) ?? Math.max(0, s.brightness))

  const clamp = (n: number) => Math.max(0, Math.min(100, Math.round(n)))
  async function set(n: number) {
    dragging = null
    typed = null
    const to = clamp(n)
    if (to === level) return
    sent = to
    await setBrightness(to, fade ? speed : 0)
    if (sent === to) sent = null
  }
  function commit() {
    if (typed === null) return
    const n = parseFloat(typed)
    if (typed.trim() === '' || Number.isNaN(n)) typed = null
    else set(n)
  }
  function setSpeed(e: Event & { currentTarget: HTMLInputElement }) {
    const n = parseFloat(e.currentTarget.value)
    if (!Number.isNaN(n)) speed = Math.max(1, Math.min(1000, Math.round(n)))
    e.currentTarget.value = String(speed)
    localStorage.setItem('fadeMsPerPercent', String(speed))
  }
  function speedKey(e: KeyboardEvent & { currentTarget: HTMLInputElement }) {
    if (e.key === 'Enter') e.currentTarget.blur()
    else if (e.key === 'Escape') e.currentTarget.value = String(speed)
  }
  function key(e: KeyboardEvent & { currentTarget: HTMLInputElement }) {
    if (e.key === 'Enter') commit()
    else if (e.key === 'Escape') {
      typed = null
      e.currentTarget.value = String(shown ?? '')
    }
  }
</script>

<div class="brightness">
  <div class="panel-title">Brightness</div>
  <div class="body">
    <div class="level">
      <label for="level" class="dim">Level</label>
      <input id="level" type="number" min="0" max="100" {disabled} value={typed ?? shown ?? ''}
        oninput={(e) => (typed = e.currentTarget.value)} onblur={commit} onkeydown={key}>
      <span class="dim">%</span>
      <output title="Actual level">{actual === null ? '–' : `${Math.round(actual)} %`}</output>
    </div>
    <input type="range" min="0" max="100" step={s.fading && dragging === null ? 'any' : 1} aria-label="Brightness" {disabled} value={position}
      oninput={(e) => { typed = null; dragging = Math.round(+e.currentTarget.value) }} onchange={(e) => set(+e.currentTarget.value)}>
    <div class="steps">
      <button disabled={disabled || level === null} onclick={() => set(level! - 5)}>−5</button>
      <button disabled={disabled || level === null} onclick={() => set(level! + 5)}>+5</button>
    </div>
    <div class="dim fade">
      <label><input type="checkbox" bind:checked={fade} onchange={() => localStorage.setItem('fade', fade ? 'on' : 'off')}>Fade</label>
      <input type="number" aria-label="Fade time per percent, in milliseconds" min="1" max="1000" disabled={!fade} value={speed} onchange={setSpeed} onkeydown={speedKey}>
      <span>ms per %</span>
    </div>
  </div>
</div>

<style>
  .brightness { flex: none; width: 230px; display: flex; flex-direction: column; border-left: 1px solid var(--line); }
  .body { display: flex; flex-direction: column; gap: 10px; padding: 12px 14px; }
  .level { display: flex; align-items: center; gap: 6px; }
  .level label { width: 40px; }
  output { margin-left: auto; font-size: 15px; color: var(--bright); }
  .level input { width: 64px; height: 26px; padding: 0 6px; font-size: 15px; }
  input[type=range] { width: 100%; }
  .steps { display: grid; grid-template-columns: 1fr 1fr; gap: 4px; }
  .steps button { height: 24px; }
  .fade, .fade label { display: flex; align-items: center; gap: 6px; }
  .fade label { width: 70px; }
  .fade input[type=number] { width: 64px; height: 22px; padding: 0 6px; }
</style>
