<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { ui, leaveConfig } from './wall.svelte'
  import { draft } from './draft.svelte'

  let { s, onclose }: { s: wall.State, onclose: () => void } = $props()
  let dialog: HTMLDialogElement
  let busy = $state(false)
  const blocked = $derived(busy || s.phase !== 'connected')
  const cardsSent = $derived(s.changes.some((c) => c.what === 'Card configuration'))
  const covered = $derived(s.screen === 'black' || s.screen === 'freeze')

  $effect(() => dialog.showModal())

  async function leave(how: string) {
    busy = true
    if (await leaveConfig(how)) onclose()
    busy = false
  }
</script>

<dialog bind:this={dialog} aria-label="Unsaved changes" oncancel={(e) => { e.preventDefault(); if (!busy) onclose() }}>
  <h2>Unsaved changes</h2>
  <div class="changes">
    {#each s.changes as c (c.what)}
      <div><span>{c.what}</span><span class="to">{c.from ? `${c.from} to ${c.to}` : c.to}</span></div>
    {/each}
    {#if draft.dirty}<div><span>Layout edits</span><span class="warn">not applied, will be lost</span></div>{/if}
    {#if cardsSent}<p>Only a power cycle of the cabinets undoes the card configuration.</p>{/if}
    {#if ui.error}<p class="err">{ui.error}</p>{/if}
  </div>
  <footer>
    <button disabled={busy} onclick={onclose}>Cancel</button>
    {#if !cardsSent || s.changes.length > 1}<button disabled={blocked} onclick={() => leave('revert')}>Revert</button>{/if}
    <button disabled={busy} onclick={() => leave('keep')}>Keep live</button>
    <button class="save" disabled={blocked || s.fading || covered} title={covered ? 'Return the screen to Normal first' : ''} onclick={() => leave('save')}>{s.applying ? 'Please wait…' : s.saving ? 'Saving…' : 'Save to flash'}</button>
  </footer>
</dialog>

<style>
  dialog { width: 400px; padding: 0; color: var(--text); background: var(--title); border: 1px solid var(--line); border-radius: 4px; box-shadow: 0 10px 30px #0009; }
  dialog::backdrop { background: #0009; }
  h2 { margin: 0; padding: 12px 14px; font-size: 12px; font-weight: 600; color: var(--bright); }
  .changes { padding: 0 14px 12px; }
  .changes div { display: flex; justify-content: space-between; align-items: center; height: 24px; border-bottom: 1px solid var(--bar); }
  .to { color: var(--bright); }
  p { margin: 10px 0 0; }
  footer { display: flex; justify-content: flex-end; gap: 6px; padding: 10px 14px; background: var(--panel); border-top: 1px solid var(--line); }
  footer button { height: 24px; padding: 0 12px; }
  .save:not(:disabled) { background: var(--bright); color: #161618; font-weight: 600; }
</style>
