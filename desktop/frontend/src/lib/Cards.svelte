<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { ui, cardId, temp, healthText, healthClass } from './wall.svelte'

  let { s }: { s: wall.State } = $props()
  const rank: Record<string, number> = { missing: 0, hot: 1, warm: 2, low: 2 }
  const rows = $derived([...s.cards].sort((a, b) =>
    (rank[a.health] ?? 3) - (rank[b.health] ?? 3) || a.port - b.port || a.card - b.card))
  const online = $derived(s.cards.filter((c) => c.health !== 'missing').length)
</script>

<aside>
  <div class="panel-title"><span>Cards</span>{#if s.cards.length}<span class="dim count">{online} of {s.cards.length}</span>{/if}</div>
  <div class="list">
    {#each rows as c (cardId(c))}
      {const id = $derived(cardId(c))}
      <button class={{ sel: ui.selected === id }} onclick={() => (ui.selected = id)}>
        <span class="dot {c.health}"></span><b>{id}</b><span class="dim">{healthText[c.health]}</span>
        <span class="t {healthClass(c.health)}">{c.health === 'low' ? c.voltage?.toFixed(1) + ' V' : temp(c)}</span>
      </button>
    {/each}
  </div>
</aside>

<style>
  aside { flex: none; width: 230px; display: flex; flex-direction: column; background: var(--panel); border-right: 1px solid var(--line); }
  .panel-title { border-bottom: 1px solid var(--line); }
  .count { font-weight: 400; }
  .list { flex: 1; overflow-y: auto; }
  button { width: 100%; height: 24px; padding: 0 10px; display: grid; grid-template-columns: 14px 44px 1fr auto; gap: 6px; align-items: center; text-align: left; border: 0; border-bottom: 1px solid #222224; border-radius: 0; background: none; }
  button:focus-visible { outline-offset: -1px; }
  b { font-weight: 600; }
  .sel { background: #3A3A3E; color: #fff; }
  .dot { width: 8px; height: 8px; border-radius: 50%; background: #55555A; }
  .dot.ok { background: var(--ok); }
  .dot.warm, .dot.low { background: var(--warn); }
  .dot.hot, .dot.missing { background: var(--err); }
</style>
