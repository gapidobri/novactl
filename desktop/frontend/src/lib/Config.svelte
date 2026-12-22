<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { ui, setKelvin, setColor, setPattern } from './wall.svelte'
  import { patterns } from './patterns'
  import { Latest } from './latest.svelte'

  let { s }: { s: wall.State } = $props()
  const MIN = 1700
  const MAX = 9900

  const disabled = $derived((s.phase !== 'connected' && s.phase !== 'reading') || s.saving || s.red < 0)
  const patternsOff = $derived(disabled || s.screen === 'black' || s.screen === 'freeze')

  // While a slider moves, only its newest position is sent, and the panel
  // shows that position rather than the wall's slightly older one.
  const kelvin = new Latest<number>(setKelvin)
  const color = new Latest<number[]>(([r, g, b]) => setColor(r, g, b))
  const rgb = $derived(color.pending ?? [s.red, s.green, s.blue])
  const k = $derived(kelvin.pending ?? (color.pending ? 0 : s.kelvin))
  let lastK = $state(6500) // where the slider rests while the colour is custom
  $effect(() => { if (k) lastK = k })

  const channels = [['Red', '#E5574B'], ['Green', '#6FBF73'], ['Blue', '#5B8FE0']]

  function typeKelvin(e: Event & { currentTarget: HTMLInputElement }) {
    const n = parseFloat(e.currentTarget.value)
    if (Number.isNaN(n)) e.currentTarget.value = k ? String(k) : ''
    else {
      const v = Math.max(MIN, Math.min(MAX, Math.round(n / 100) * 100))
      e.currentTarget.value = String(v)
      kelvin.send(v)
    }
  }
  function setChannel(i: number, text: string) {
    const n = parseFloat(text)
    if (Number.isNaN(n)) return
    color.send(rgb.map((v, j) => (j === i ? Math.max(0, Math.min(255, Math.round(n))) : v)))
  }
  function key(e: KeyboardEvent & { currentTarget: HTMLInputElement }, value: number) {
    if (e.key === 'Enter') e.currentTarget.blur()
    else if (e.key === 'Escape') e.currentTarget.value = value ? String(value) : ''
  }
</script>

<nav>
  <button class="on" aria-current="page">
    <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><path d="M4 4h8v8H4zM6 1v3M10 1v3M6 12v3M10 12v3M1 6h3M1 10h3M12 6h3M12 10h3" /></svg>Processor</button>
</nav>
<div class="panel">
  <div class="panel-title"><span>Processor</span>{#if ui.error}<span class="err error">{ui.error}</span>{/if}</div>
  <div class="body">
    <div class="group">
      <h3>Colour</h3>
      <div class="grid">
        <label for="kelvin">Temperature</label>
        <input type="range" min={MIN} max={MAX} step="100" aria-label="Colour temperature" {disabled} value={k || lastK} oninput={(e) => kelvin.send(+e.currentTarget.value)}>
        <span class="unit"><input id="kelvin" type="number" min={MIN} max={MAX} step="100" placeholder="Custom" {disabled} value={k || ''} onchange={typeKelvin} onkeydown={(e) => key(e, k)}><span class="dim">K</span></span>
        {#each channels as [name, tint], i (name)}
          <label for="ch{i}">{name}</label>
          <input type="range" min="0" max="255" aria-label={name} {disabled} style:accent-color={tint} value={Math.max(0, rgb[i])} oninput={(e) => setChannel(i, e.currentTarget.value)}>
          <input id="ch{i}" type="number" min="0" max="255" {disabled} value={rgb[i] < 0 ? '' : rgb[i]} onkeydown={(e) => key(e, rgb[i])}
            onchange={(e) => { setChannel(i, e.currentTarget.value); e.currentTarget.value = String(rgb[i]) }}>
        {/each}
      </div>
    </div>
    <div class="group">
      <h3>Test pattern</h3>
      <div class="patterns">
        {#each patterns as p (p.id)}
          <button class={{ on: s.pattern === p.id }} aria-label={p.name} title={p.name} aria-pressed={s.pattern === p.id} disabled={patternsOff} style:background={p.fill} onclick={() => setPattern(p.id)}></button>
        {/each}
      </div>
      <span class="dim">{patterns.find((p) => p.id === s.pattern)?.name ?? s.pattern}</span>
    </div>
  </div>
</div>

<style>
  nav { flex: none; width: 76px; background: var(--bar); border-right: 1px solid var(--line); }
  nav button { width: 100%; height: 44px; border: 0; border-bottom: 1px solid var(--bg); border-radius: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px; font-size: 11px; background: none; color: var(--dim); }
  nav .on, nav .on:active { background: #3A3A3E; color: #fff; }
  .panel { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .panel-title { gap: 20px; }
  .error { font-weight: 400; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
  .body { flex: 1; overflow: auto; display: flex; padding: 12px 0; }
  .group { padding: 0 18px; display: flex; flex-direction: column; gap: 8px; }
  .group + .group { border-left: 1px solid var(--bg); }
  h3 { margin: 0; height: 18px; font-size: 12px; font-weight: 600; color: var(--dim); }
  .grid { display: grid; grid-template-columns: 80px 160px 76px; gap: 6px 10px; align-items: center; }
  .grid input[type=range] { width: 100%; }
  .grid input[type=number] { width: 62px; height: 22px; padding: 0 6px; }
  .unit { display: flex; align-items: center; gap: 4px; }
  .patterns { display: grid; grid-template-columns: repeat(5, 34px); gap: 6px; }
  .patterns button { height: 26px; border-radius: 2px; }
  .patterns button:disabled { opacity: .35; }
  .patterns .on { outline: 2px solid var(--bright); outline-offset: 1px; }
</style>
