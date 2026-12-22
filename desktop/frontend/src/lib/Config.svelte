<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import type { wall } from '../../wailsjs/go/models'
  import { ui, wallState, setLayout, sendProblem } from './wall.svelte'
  import { draft } from './draft.svelte'
  import Layout from './Layout.svelte'
  import Cabinets from './Cabinets.svelte'
  import Processor from './Processor.svelte'

  let { s }: { s: wall.State } = $props()
  const tabs = [
    { id: 'layout', name: 'Layout', icon: 'M2 2h5v5H2zM9 2h5v5H9zM2 9h5v5H2zM9 9h5v5H9z' },
    { id: 'processor', name: 'Processor', icon: 'M4 4h8v8H4zM6 1v3M10 1v3M6 12v3M10 12v3M1 6h3M1 10h3M12 6h3M12 10h3' },
    { id: 'cabinets', name: 'Cabinets', icon: 'M2 3h12v10H2zM2 8h12M8 3v10' },
  ] as const

  onMount(() => draft.load(s))
  $effect(() => { const now = s; untrack(() => draft.follow(now)) })

  const problem = $derived(draft.problem(s))
  const blocked = $derived(s.phase !== 'connected' || s.saving || !!s.job || s.fading || s.screen === 'black' || s.screen === 'freeze')
  const retry = $derived(s.changes.some((c) => c.to === 'partly sent'))

  async function apply() {
    draft.drawing = false
    if (await setLayout(draft.grid)) draft.load(wallState.state!)
  }
</script>

<nav>
  {#each tabs as t (t.id)}
    <button class={{ on: ui.tab === t.id }} aria-current={ui.tab === t.id ? 'page' : undefined} onclick={() => { ui.tab = t.id; ui.error = '' }}>
      <svg aria-hidden="true" width="16" height="16" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.3"><path d={t.icon} /></svg>{t.name}</button>
  {/each}
</nav>
<div class="panel">
  <div class="panel-title">
    <span>{tabs.find((t) => t.id === ui.tab)?.name}</span>
    <div class="right">
      {#if ui.error}<span class="err error" title={ui.error}>{ui.error}</span>
      {:else if ui.tab !== 'layout' && s.job}<span class="dim error">{s.job}…</span>
      {:else if ui.tab === 'cabinets' && sendProblem(s)}<span class="warn error" title={sendProblem(s)}>{sendProblem(s)}</span>
      {:else if ui.tab === 'layout' && draft.dirty && problem}<span class="warn error">{problem}</span>{/if}
      {#if ui.tab === 'layout'}
        <button disabled={!draft.dirty || s.applying} onclick={() => { ui.error = ''; draft.load(s) }}>Discard</button>
        <button class="apply" disabled={blocked || !!problem || (!draft.dirty && !retry)}
          title={s.screen === 'black' || s.screen === 'freeze' ? 'Return the screen to Normal first' : ''} onclick={apply}>{s.applying ? 'Applying…' : 'Apply'}</button>
      {/if}
    </div>
  </div>
  {#if ui.tab === 'layout'}<Layout {s} />{:else if ui.tab === 'cabinets'}<Cabinets {s} />{:else}<Processor {s} />{/if}
</div>

<style>
  nav { flex: none; width: 76px; background: var(--bar); border-right: 1px solid var(--line); }
  nav button { width: 100%; height: 44px; border: 0; border-bottom: 1px solid var(--bg); border-radius: 0; display: flex; flex-direction: column; align-items: center; justify-content: center; gap: 3px; font-size: 11px; background: none; color: var(--dim); }
  nav .on, nav .on:active { background: #3A3A3E; color: #fff; }
  .panel { flex: 1; min-width: 0; display: flex; flex-direction: column; }
  .panel-title { gap: 20px; }
  .right { min-width: 0; display: flex; align-items: center; gap: 6px; }
  .right button { flex: none; height: 20px; padding: 0 12px; font-weight: 400; }
  .right .apply:not(:disabled) { background: var(--bright); color: #161618; font-weight: 600; }
  .error { font-weight: 400; padding-right: 8px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
</style>
