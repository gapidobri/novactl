<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { draft, portTint, MAX_SIDE, PORT_PIXELS, type Corner } from './draft.svelte'

  let { s }: { s: wall.State } = $props()
  const corners: { id: Corner, name: string, path: string }[] = [
    { id: 'tl', name: 'Start top left', path: '3,3 23,3 23,11 3,11 3,19 23,19' },
    { id: 'tr', name: 'Start top right', path: '23,3 3,3 3,11 23,11 23,19 3,19' },
    { id: 'bl', name: 'Start bottom left', path: '3,19 23,19 23,11 3,11 3,3 23,3' },
    { id: 'br', name: 'Start bottom right', path: '23,19 3,19 3,11 23,11 23,3 3,3' },
  ]
  const loads = $derived(draft.paths.map((p) => p.length * draft.cabW * draft.cabH))

  function size(e: Event & { currentTarget: HTMLInputElement }, side: 'cols' | 'rows') {
    const n = Math.round(parseFloat(e.currentTarget.value))
    const v = Number.isNaN(n) ? draft[side] : Math.max(1, Math.min(MAX_SIDE, n))
    e.currentTarget.value = String(v)
    if (v !== draft[side]) draft.resize(side === 'cols' ? v : draft.cols, side === 'rows' ? v : draft.rows)
  }
  const enter = (e: KeyboardEvent & { currentTarget: HTMLInputElement }) => { if (e.key === 'Enter') e.currentTarget.blur() }
</script>

<div class="body">
  <div class="group">
    <h3>Size</h3>
    <div class="grid">
      <label for="cols">Columns</label><input id="cols" type="number" min="1" max={MAX_SIDE} disabled={s.applying} value={draft.cols} onchange={(e) => size(e, 'cols')} onkeydown={enter}>
      <label for="rows">Rows</label><input id="rows" type="number" min="1" max={MAX_SIDE} disabled={s.applying} value={draft.rows} onchange={(e) => size(e, 'rows')} onkeydown={enter}>
      <span class="dim">Cabinet</span><span>{draft.cabW} × {draft.cabH}</span>
      <span class="dim">Screen</span><span>{draft.cols * draft.cabW} × {draft.rows * draft.cabH}</span>
    </div>
  </div>
  <div class="group">
    <h3>Cabling</h3>
    <div class="row"><span class="dim">Port</span><div class="ports">
      {#each draft.paths as _, i (i)}
        <button class={['port', { on: draft.port === i + 1 }]} aria-label="Port {i + 1}" aria-pressed={draft.port === i + 1} disabled={s.applying} onclick={() => (draft.port = i + 1)}><i style:background={portTint(i + 1)}></i>{i + 1}</button>
      {/each}
    </div></div>
    <div class="row"><span class="dim">Start</span>
      {#each corners as c (c.id)}
        <button class="corner" aria-label={c.name} title={c.name} disabled={s.applying || (!draft.path.length && !draft.free)} onclick={() => draft.start(c.id)}>
          <svg aria-hidden="true" width="26" height="22" viewBox="0 0 26 22" fill="none" stroke="currentColor" stroke-width="1.4"><polyline points={c.path} /><circle cx={c.path.split(/[ ,]/)[0]} cy={c.path.split(/[ ,]/)[1]} r="2" fill="currentColor" /></svg>
        </button>
      {/each}
    </div>
    <div class="row"><span></span>
      <button class={{ on: draft.drawing }} aria-pressed={draft.drawing} disabled={s.applying} onclick={() => (draft.drawing = !draft.drawing)}>Draw path</button>
      <button disabled={s.applying || !draft.path.length} onclick={() => draft.clear()}>Clear port</button>
    </div>
  </div>
  <div class="group loads">
    <h3>Port load</h3>
    {#each loads as px, i (i)}{#if px || loads.length <= 4 || draft.port === i + 1}
      {const part = $derived(px / PORT_PIXELS)}
      <div class="load">
        <span>Port {i + 1}</span>
        <span class="bar"><span class={{ over: part > 1 }} style:width="{Math.min(1, part) * 100}%"></span></span>
        <span class={part > 1 ? 'err' : 'dim'}>{px ? `${draft.paths[i].length} cabinets, ${Math.round(part * 100)} %` : 'unused'}</span>
      </div>
    {/if}{/each}
  </div>
</div>

<style>
  .body { flex: 1; overflow: auto; display: flex; padding: 12px 0; }
  .group { padding: 0 18px; display: flex; flex-direction: column; gap: 8px; }
  .group + .group { border-left: 1px solid var(--bg); }
  h3 { margin: 0; height: 18px; font-size: 12px; font-weight: 600; color: var(--dim); }
  .grid { display: grid; grid-template-columns: 70px 64px; gap: 6px 10px; align-items: center; white-space: nowrap; }
  .grid input { height: 22px; padding: 0 6px; }
  .row { display: flex; align-items: center; gap: 6px; }
  .row > span { width: 40px; }
  .ports { display: grid; grid-template-columns: repeat(5, 34px); gap: 6px; }
  .row button { height: 22px; padding: 0 10px; white-space: nowrap; }
  .row .port { width: 34px; padding: 0; display: flex; align-items: center; justify-content: center; gap: 4px; }
  .port i { width: 9px; height: 9px; border-radius: 2px; }
  .row .corner { width: 44px; height: 38px; padding: 0; display: flex; align-items: center; justify-content: center; }
  .on, .on:active { background: #5A5A60; color: #fff; }
  .loads { flex: 1 1 200px; max-width: 380px; }
  .load { display: grid; grid-template-columns: 42px 1fr 124px; gap: 8px; align-items: center; height: 22px; white-space: nowrap; }
  .load > :last-child { text-align: right; }
  .bar { height: 8px; background: var(--well); }
  .bar span { display: block; height: 100%; background: #8A8A90; }
  .bar .over { background: var(--err); }
</style>
