<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { ui, save, rescan, pick, enterConfig, leaveConfig } from './wall.svelte'
  import { draft } from './draft.svelte'
  import LeaveDialog from './LeaveDialog.svelte'

  let { s }: { s: wall.State } = $props()
  let open = $state(false)
  let leaving = $state(false)

  const label = (d: wall.Device) => [d.name, d.model || 'Controller', d.via].filter(Boolean).join(' · ')
  const title = $derived(
    s.phase === 'choosing' ? 'Choose a controller'
      : s.device ? label(s.device)
      : 'No controller')

  function configure() {
    if (!s.config) enterConfig()
    else if (s.changes.length || draft.dirty) {
      ui.error = ''
      leaving = true
    } else leaveConfig('keep')
  }
  function toggle() {
    open = !open
    if (open) rescan()
  }
  function choose(id: string) {
    open = false
    pick(id)
  }
</script>

<svelte:window onkeydown={(e) => { if (e.key === 'Escape') open = false }} />

<header>
  <span class="name">NovaCTL</span>
  <button class={['panel', { on: ui.cards }]} aria-pressed={ui.cards} onclick={() => (ui.cards = !ui.cards)}>Cards</button>
  <div class="device">
    <button class={['title', { pick: s.phase === 'choosing' }]} aria-haspopup="menu" aria-expanded={open} onclick={toggle}>
      {title}<svg aria-hidden="true" width="8" height="5" viewBox="0 0 8 5"><path d="M0 0h8L4 5z" fill="currentColor" /></svg>
    </button>
    {#if open}
      <button class="away" aria-label="Close" tabindex="-1" onclick={() => (open = false)}></button>
      <div class="menu" role="menu">
        {#each s.devices as d (d.id)}
          <button class={{ current: d.id === s.device?.id && s.phase !== 'choosing' }} role="menuitem" onclick={() => choose(d.id)}>
            <span>{[d.name, d.model || 'Controller'].filter(Boolean).join(' · ')}</span><span class="dim">{d.via}</span>
          </button>
        {/each}
        {#if s.scanning}<div class="dim">Searching…</div>
        {:else if !s.devices.length}<div class="dim">No controllers found</div>{/if}
      </div>
    {/if}
  </div>
  <div class="flash">
    {#if s.saving}<span class="dim">Saving…</span>
    {:else if s.unsaved}<button class="warn" disabled={s.phase !== 'connected' || s.screen !== 'normal' || s.fading || s.applying}
        title={s.screen !== 'normal' ? 'Return the screen to Normal first' : 'Save to flash'} onclick={save}>Not saved to flash</button>
    {:else if s.saved}<span class="dim">Saved</span>{/if}
  </div>
  <button class={['configure', { active: s.config }]} disabled={!s.config && s.phase !== 'connected' || s.saving || s.applying} onclick={configure}>{s.config ? 'Done configuring' : 'Configure'}</button>
</header>
{#if leaving}<LeaveDialog {s} onclose={() => (leaving = false)} />{/if}

<style>
  header { flex: none; display: flex; align-items: center; height: 34px; padding: 0 8px; background: var(--bar); border-bottom: 1px solid var(--line); }
  .name { font-weight: 600; color: var(--bright); padding-right: 14px; }
  .panel { height: 24px; padding: 0 10px; }
  .panel.on { background: #5A5A60; color: #fff; }
  .device { position: absolute; left: 50%; transform: translateX(-50%); z-index: 5; }
  .title { height: 24px; padding: 0 10px; border-color: transparent; background: none; color: var(--dim); display: flex; align-items: center; gap: 7px; }
  .title:hover, .title[aria-expanded=true] { background: var(--title); color: var(--text); }
  .title.pick { color: var(--warn); }
  .away { position: fixed; inset: -100vh -100vw; border: 0; background: none !important; }
  .menu { position: absolute; top: 28px; left: 50%; transform: translateX(-50%); min-width: 260px; padding: 4px 0; background: var(--title); border: 1px solid var(--line); border-radius: 4px; box-shadow: 0 8px 24px #000a; }
  .menu button { width: 100%; height: 26px; padding: 0 12px; border: 0; border-radius: 0; background: none; display: flex; align-items: center; justify-content: space-between; gap: 24px; white-space: nowrap; }
  .menu button:hover, .menu button:focus-visible { background: #4A4A4F; color: #fff; outline: none; }
  .menu .current { font-weight: 600; color: var(--bright); }
  .menu div { padding: 4px 12px; }
  .flash { margin-left: auto; padding-right: 10px; }
  .configure { height: 24px; padding: 0 14px; }
  .configure.active:not(:disabled) { background: var(--bright); color: #161618; font-weight: 600; }
  .flash button { height: 24px; padding: 0 12px; }
  .flash button:disabled { opacity: .5; color: var(--warn); }
</style>
