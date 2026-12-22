<script lang="ts">
  import { onMount } from 'svelte'
  import type { wall } from '../../wailsjs/go/models'
  import { ui, cardId, compare, temp, volt, checkCards, identify, sendConfig, openConfig, sendProblem } from './wall.svelte'

  let { s }: { s: wall.State } = $props()

  const online = $derived(s.cards.filter((c) => c.health !== 'missing'))
  const card = $derived(s.cards.find((c) => cardId(c) === ui.selected))
  const checked = $derived(online.filter((c) => c.config).length)
  const covered = $derived(s.screen === 'black' || s.screen === 'freeze')
  const why = $derived(sendProblem(s))
  const blocked = $derived(s.saving || !!s.job || !!why)

  onMount(() => {
    if (!card && online.length) ui.selected = cardId(online[0])
  })

  function summary(same: number) {
    if (!s.check) return 'Not compared'
    if (checked < online.length) return `Reading, ${checked} of ${online.length}`
    return same === online.length ? `All ${same} match` : `${same} match, ${online.length - same} differ`
  }
  const likeCard = $derived(online.filter((c) => compare(c, card) === 'matches').length)
  const likeFile = $derived(online.filter((c) => c.fileMatch).length)
  const typical = $derived(card && card.health !== 'missing' ? card : online[0])
</script>

<div class="body">
  <div class="group">
    <h3>Cabinet {card ? cardId(card) : ''}</h3>
    {#if card}
      <div class="facts">
        <span class="dim">Position</span><span>{s.layoutKnown ? `${card.x}, ${card.y}` : '–'}</span>
        <span class="dim">Size</span><span>{card.w} × {card.h}</span>
        <span class="dim">Module</span><span>{card.module || '–'}</span>
        <span class="dim">Driver chip</span><span title={card.chip}>{card.chip || '–'}</span>
        <span class="dim">Scan</span><span>{card.scan || '–'}</span>
        <span class="dim">Health</span><span class={{ err: card.health === 'missing' }}>{card.health === 'missing' ? 'no reply' : `${temp(card)} ${volt(card)}`}</span>
      </div>
      <button class={{ on: s.identify === cardId(card) }} disabled={s.phase !== 'connected' || covered || !!s.job || card.health === 'missing'} title={covered ? 'Return the screen to Normal first' : ''} onclick={() => identify(cardId(card))}>Identify on wall</button>
    {:else}<span class="dim">None selected</span>{/if}
  </div>
  <div class="group">
    <h3>Card configuration</h3>
    <div class="facts">
      <span class="dim">Source</span><span>{card ? `Cabinet ${cardId(card)}` : '–'}</span>
      <span class="dim">Cabinets</span><span class={{ warn: !!card?.config && checked === online.length && likeCard < online.length }}>{card?.health === 'missing' ? '–' : summary(likeCard)}</span>
      <span class="dim">Check</span><span>{s.check === 'quick' ? 'Quick' : s.check ? 'Full' : '–'}</span>
    </div>
    <div class="buttons">
    <button disabled={blocked || !card || card.health === 'missing'} title={why} onclick={() => sendConfig(cardId(card!))}>Send to all</button>
      <button disabled={s.phase !== 'connected' || s.saving || !!s.job || s.checking} onclick={() => checkCards(s.check === 'quick')}>{s.check === 'quick' ? 'Full check' : 'Compare'}</button>
    </div>
  </div>
  <div class="group">
    <h3>From file</h3>
    {#if s.file}
      <div class="facts">
        <span class="dim">File</span><span title={s.file.name}>{s.file.name}</span>
        <span class="dim">Size</span><span class={{ warn: !!typical && (typical.w !== s.file.w || typical.h !== s.file.h) }}>{s.file.w} × {s.file.h}</span>
        <span class="dim">Module</span><span class={{ warn: !!typical && typical.module !== s.file.module }}>{s.file.module}</span>
        <span class="dim">Driver chip</span><span class={{ warn: !!typical && typical.chip !== s.file.chip }} title={s.file.chip}>{s.file.chip}</span>
        <span class="dim">Cabinets</span><span>{summary(likeFile)}</span>
      </div>
    {:else}<span class="dim">No file open</span>{/if}
    <div class="buttons">
      <button disabled={!!s.job} onclick={openConfig}>Open…</button>
      {#if s.file}<button disabled={blocked} title={why} onclick={() => sendConfig('')}>Send to all</button>{/if}
    </div>
  </div>
</div>

<style>
  .body { flex: 1; overflow: auto; display: flex; padding: 12px 0; }
  .group { padding: 0 18px; display: flex; flex-direction: column; gap: 8px; }
  .group + .group { border-left: 1px solid var(--bg); }
  h3 { margin: 0; height: 18px; font-size: 12px; font-weight: 600; color: var(--dim); }
  .group { min-width: 0; }
  .facts { display: grid; grid-template-columns: 74px minmax(0, 150px); gap: 3px 10px; white-space: nowrap; }
  .facts span { overflow: hidden; text-overflow: ellipsis; }
  button { height: 22px; padding: 0 12px; align-self: flex-start; }
  .buttons { display: flex; gap: 6px; }
  .on { background: #5A5A60; color: #fff; }
</style>
