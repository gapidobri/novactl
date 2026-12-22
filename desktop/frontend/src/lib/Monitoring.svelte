<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { healthClass } from './wall.svelte'

  let { s }: { s: wall.State } = $props()
  const online = $derived(s.cards.filter((c) => c.health !== 'missing'))
  const hottest = $derived(online.reduce<wall.Card | null>((a, c) => (c.temperature != null && (a?.temperature == null || c.temperature > a.temperature) ? c : a), null))
  const lowest = $derived(online.reduce<wall.Card | null>((a, c) => (c.voltage != null && (a?.voltage == null || c.voltage < a.voltage) ? c : a), null))
  const ports = $derived.by(() => {
    const m = new Map<number, { n: number, missing: number }>()
    for (const c of s.cards) {
      const p = m.get(c.port) ?? { n: 0, missing: 0 }
      p.n++
      if (c.health === 'missing') p.missing++
      m.set(c.port, p)
    }
    return [...m]
  })
  const hotClass = $derived(hottest && hottest.health !== 'low' ? healthClass(hottest.health) : '')
</script>

<div class="monitoring">
  <div class="panel-title">Monitoring</div>
  <div class="tiles">
    <div><div class="dim">Online</div><div class={['big', { err: online.length < s.cards.length }]}>{s.cards.length ? `${online.length} / ${s.cards.length}` : '–'}</div></div>
    <div><div class="dim">Hottest</div><div class="big {hotClass}">{hottest?.temperature != null ? hottest.temperature.toFixed(1) + '°' : '–'}</div></div>
    <div><div class="dim">Lowest V</div><div class={['big', { warn: lowest?.health === 'low' }]}>{lowest?.voltage?.toFixed(1) ?? '–'}</div></div>
  </div>
  <div class="facts">
    <span>Controller</span><span class="v">{s.device?.model || '–'}</span><span>Firmware</span><span class="v">{s.firmware || '–'}</span>
    <span>Colour temp</span><span class="v">{s.colorTemp || '–'}</span><span>Gamma</span><span class="v">{s.gamma ? s.gamma.toFixed(1) : '–'}</span>
    {#each ports as [port, p] (port)}
      <span>Port {port}</span><span class="v">{p.n} {p.n === 1 ? 'card' : 'cards'}{#if p.missing}, <span class="err nowrap">{p.missing} missing</span>{/if}</span>
    {/each}
  </div>
</div>

<style>
  .monitoring { flex: 1 1 280px; min-width: 0; display: flex; flex-direction: column; border-right: 1px solid var(--line); }
  .tiles { flex: none; display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); gap: 1px; margin: 10px; background: var(--line); border: 1px solid var(--line); }
  .tiles > div { padding: 8px; background: #1E1E20; }
  .big { font-size: 18px; }
  .big:not(.warn):not(.err) { color: var(--bright); }
  .facts { flex: 1; overflow-y: auto; align-content: start; display: grid; grid-template-columns: 84px minmax(0, 1fr) 66px minmax(0, 1fr); gap: 3px 10px; padding: 0 12px 10px; color: var(--dim); }
  .nowrap { white-space: nowrap; }
  .v { color: var(--text); }
</style>
