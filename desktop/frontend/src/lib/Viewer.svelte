<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  import { ui, wallState, refresh, cardId, temp, volt, compare, healthClass, setScreen } from './wall.svelte'
  import { tempColor, voltColor, tempLegend, voltLegend, median } from './scale'
  import { patterns } from './patterns'
  import { draft } from './draft.svelte'
  import Cabling from './Cabling.svelte'
  import HoldButton from './HoldButton.svelte'

  let { s }: { s: wall.State } = $props()
  let zoom = $state('fit')
  let vw = $state(0)
  let vh = $state(0)

  const MARGIN = 20
  // The Layout tab shows the layout being edited, not the wall's.
  const cabling = $derived(s.config && ui.tab === 'layout' && draft.cols > 0)
  const width = $derived(cabling ? draft.cols * draft.cabW : s.width)
  const height = $derived(cabling ? draft.rows * draft.cabH : s.height)
  const scale = $derived.by(() => {
    if (zoom !== 'fit' || !width || !height) return 1
    // Small walls stop at a readable cabinet size instead of filling the view.
    const biggest = cabling ? Math.max(draft.cabW, draft.cabH) : Math.max(...s.cards.map((c) => Math.max(c.w, c.h)))
    return Math.max(0.05, Math.min((vw - 2 * MARGIN) / width, (vh - 2 * MARGIN) / height, 160 / biggest))
  })
  // In Configuration the overlay follows the tab; Processor shows the pattern.
  const overlay = $derived(s.config ? 'id' : ui.overlay)
  const pattern = $derived(s.config && s.screen !== 'black' ? patterns.find((p) => p.id === s.pattern && p.id !== 'off') : undefined)
  const comparing = $derived(s.config && ui.tab === 'cabinets' && !pattern)
  const history = $derived(overlay === 'temp' || overlay === 'volt' ? wallState.history : null)
  const usable = $derived((s.phase === 'connected' || s.phase === 'reading') && !s.applying)
  const selected = $derived(s.cards.find((c) => cardId(c) === ui.selected))
  const selectedInfo = $derived(selected ? ['', `port ${selected.port}`,
    s.layoutKnown && !cabling ? `x ${selected.x}  y ${selected.y}` : null,
    selected.health === 'missing' ? 'no reply' : `${temp(selected)} ${volt(selected)}`.trim() || null,
  ].filter((t) => t !== null).join('  ·  ') : '')
  const names: Record<string, string> = { normal: 'Normal', freeze: 'Freeze', black: 'Blackout', test: 'Test pattern' }

  const notice = $derived(
    s.phase === 'searching' ? s.problem || 'Looking for a controller…'
      : s.phase === 'choosing' ? 'More than one controller found'
      : s.phase === 'connecting' ? s.problem || 'Connecting…'
      : s.applying ? s.job + '…'
      : s.cards.length ? ''
      : s.phase === 'reading' ? 'Reading the wall…' : 'No receiving cards reply')

  const medianVolt = $derived(median(s.cards.flatMap((c) => (c.voltage == null ? [] : [c.voltage]))))
  const legend = $derived(overlay === 'temp' ? tempLegend : overlay === 'volt' && medianVolt !== null ? voltLegend(medianVolt) : null)

  function color(c: wall.Card) {
    if (s.screen === 'black' || c.health === 'missing') return undefined
    if (pattern) return pattern.fill
    if (overlay === 'temp' && c.temperature != null) return tempColor(c.temperature)
    if (overlay === 'volt' && c.voltage != null && medianVolt !== null) return voltColor(c.voltage, medianVolt)
  }

  function tile(c: wall.Card) {
    const id = cardId(c)
    if (s.screen === 'black' && c.health !== 'missing') return { main: id, sub: '', cls: '' }
    if (c.health === 'missing') return { main: id, sub: 'no reply', cls: 'err' }
    if (comparing) {
      const how = compare(c, selected)
      return { main: id, sub: how || (c.configError ? "can't read" : s.checking ? 'reading' : ''), cls: how === 'differs' || !how && c.configError ? 'warn' : '' }
    }
    const cls = healthClass(c.health)
    if (overlay === 'temp') return { main: temp(c) || '–', sub: id, cls: '' }
    if (overlay === 'volt') return { main: volt(c) || '–', sub: id, cls: '' }
    if (overlay === 'id' || !cls) return { main: id, sub: '', cls: '' }
    return { main: id, sub: c.health === 'low' ? 'low ' + volt(c) : c.health + ' ' + temp(c), cls }
  }

  // Points of a card's history in a 100 x 100 box, right-aligned.
  function spark(i: number) {
    const v = history?.series?.[i]
    if (!history || !v || v.length < 2) return ''
    const span = history.hi - history.lo || 1
    return v.map((y, j) => `${((30 - v.length + j) * 100 / 29).toFixed(1)},${(94 - (y - history.lo) / span * 62).toFixed(1)}`).join(' ')
  }
  const sparkStart = (pts: string) => pts.slice(0, pts.indexOf(','))
</script>

<main>
  <div class="bar">
    {#if s.config}
      <span class="dim">Overlay</span><span>{cabling ? 'Cabling' : comparing ? 'Card configuration' : pattern ? 'Test pattern' : 'None'}</span>
    {:else}
    <label class="dim">Overlay
      <select bind:value={ui.overlay} onchange={refresh}>
        <option value="status">Status</option><option value="temp">Temperature</option><option value="volt">Voltage</option><option value="id">Card ID</option>
      </select></label>
    {/if}
    <div class="space"></div>
    {#if legend}
      <span class="legend dim">{legend.lo}<span class="ramp" style:background={legend.bar}></span>{legend.hi}</span>
    {/if}
    {#if history && history.hi > history.lo}
      <span class="dim">Graphs: last 10 min, {overlay === 'temp' ? `${history.lo.toFixed(0)}–${history.hi.toFixed(0)} °C` : `${history.lo.toFixed(1)}–${history.hi.toFixed(1)} V`}</span>
    {/if}
    {#if s.cards.length}<span class="dim">{cabling || s.layoutKnown ? `${width} × ${height}` : 'Cabling order'}</span>{/if}
    <select bind:value={zoom} aria-label="Zoom"><option value="fit">Fit</option><option value="100">100%</option></select>
  </div>

  <div class="view" bind:clientWidth={vw} bind:clientHeight={vh}>
    {#if cabling}
      <div class={['edit', { stale: !usable }]}><Cabling {scale} locked={!usable} /></div>
    {:else if s.cards.length}
      <div class={['wall', { stale: !usable }]} style:width="{s.width * scale}px" style:height="{s.height * scale}px">
        {#each s.cards as c, i (cardId(c))}
          {const t = $derived(tile(c))}
          {const size = $derived(Math.min(c.w, c.h) * scale)}
          {const pts = $derived(c.health !== 'missing' && s.screen !== 'black' ? spark(i) : '')}
          <button class={[`tile ${c.health}`, { differs: comparing && compare(c, selected) === 'differs', patterned: !!pattern && c.health !== 'missing', black: s.screen === 'black' && c.health !== 'missing', plain: overlay !== 'status', values: overlay === 'temp' || overlay === 'volt', sel: ui.selected === cardId(c), lit: s.identify === cardId(c) }]}
            aria-label="Cabinet {cardId(c)}"
            style:background={color(c)} style:left="{c.x * scale}px" style:top="{c.y * scale}px" style:width="{c.w * scale - 1}px" style:height="{c.h * scale - 1}px"
            onclick={() => (ui.selected = cardId(c))}>
            {#if pts}
              <svg aria-hidden="true" viewBox="0 0 100 100" preserveAspectRatio="none">
                <polygon points="{sparkStart(pts)},100 {pts} 100,100" /><polyline points={pts} />
              </svg>
            {/if}
            {#if size >= 34}<span class="main {overlay !== 'status' ? t.cls : ''}">{t.main}</span>{/if}
            {#if size >= 54}<span class="sub {t.cls}">{t.sub}</span>{/if}
          </button>
        {/each}
      </div>
    {/if}
    {#if notice}<div class={['notice', { over: s.cards.length > 0 }]}>{notice}</div>{/if}
  </div>

  <div class="info dim">
    {#if selected}
      <span>Selected <span class="val">{cardId(selected)}</span>{selectedInfo}</span>
    {:else}<span></span>{/if}
    <span>Screen <span class="val">{names[s.screen] ?? '–'}</span></span>
  </div>

  <div class="screens">
    <button class={{ on: s.screen === 'normal' }} disabled={!usable || s.saving} onclick={() => setScreen('normal')}>
      <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10"><path d="M2 1L9 5L2 9Z" fill="currentColor" /></svg>Normal</button>
    <HoldButton label="Freeze" icon="M2 1H4V9H2ZM6 1H8V9H6Z" active={s.screen === 'freeze'} disabled={!usable || s.saving || s.screen === 'black'} onheld={() => setScreen('freeze')} />
    <HoldButton label="Blackout" icon="M1 1H9V9H1Z" danger active={s.screen === 'black'} disabled={!usable || s.saving} onheld={() => setScreen('black')} />
  </div>
</main>

<style>
  main { flex: 1; min-width: 0; display: flex; flex-direction: column; background: var(--viewer); }
  .bar { flex: none; display: flex; align-items: center; gap: 12px; height: 28px; padding: 0 10px; background: var(--bar); border-bottom: 1px solid var(--line); }
  .bar label { display: flex; align-items: center; gap: 6px; }
  .bar select { height: 20px; color: var(--text); }
  .space { flex: 1; }
  .view { flex: 1; min-height: 0; position: relative; overflow: auto; display: flex; padding: 20px; }
  .wall { position: relative; flex: none; margin: auto; }
  .edit { margin: auto; }
  .stale { opacity: .35; }
  .tile { position: absolute; padding: 4px 5px; border: 0; border-radius: 0; overflow: hidden; display: flex; flex-direction: column; justify-content: space-between; align-items: flex-start; font-size: 11px; background: #26262A; }
  .tile:active { color: inherit; }
  .tile.missing, .tile.missing:active, .tile.hot:not(.plain) { background: #3B1F1D !important; }
  .tile.missing.values, .tile.missing.values:active { background: #1C1C1E !important; }
  .tile.warm:not(.plain), .tile.low:not(.plain) { background: #3A3420 !important; }
  .tile.differs { background: #3A3420 !important; }
  .tile.black { background: #000 !important; }
  .tile.lit { background: #F2F2F2 !important; }
  .tile.lit span { color: #161618 !important; }
  .tile.sel { box-shadow: inset 0 0 0 2px var(--bright); }
  .tile span { position: relative; white-space: nowrap; }
  .patterned span { background: #161618; padding: 0 3px; }
  .main { font-weight: 600; color: var(--bright); }
  .main.warn { color: var(--warn); }
  .main.err { color: var(--err); }
  .black .main { color: #6A6A6E; }
  .sub { font-size: 10px; }
  .sub:not(.warn):not(.err) { color: var(--dim); }
  .values:not(.black) .sub:not(.err) { color: #FFFFFFB3; }
  .legend { display: flex; align-items: center; gap: 6px; }
  .ramp { width: 90px; height: 8px; border: 1px solid var(--line); }
  .tile svg { position: absolute; inset: 0; width: 100%; height: 100%; pointer-events: none; color: var(--text); }
  polygon { fill: currentColor; fill-opacity: .07; }
  polyline { fill: none; stroke: currentColor; stroke-opacity: .55; stroke-width: 1.2; vector-effect: non-scaling-stroke; }
  .notice { position: absolute; inset: 0; display: flex; align-items: center; justify-content: center; text-align: center; padding: 0 40px; color: var(--dim); font-size: 13px; pointer-events: none; }
  .notice.over { color: var(--bright); }
  .info { flex: none; display: flex; align-items: center; justify-content: space-between; height: 26px; padding: 0 10px; background: #1E1E20; border-top: 1px solid var(--line); white-space: pre; }
  .val { color: var(--bright); }
  .screens { flex: none; display: flex; align-items: center; justify-content: center; gap: 6px; height: 44px; background: var(--bar); border-top: 1px solid var(--line); }
  .screens > button { height: 30px; padding: 0 12px; display: flex; align-items: center; gap: 6px; }
  .screens > .on, .screens > .on:active { background: #5A5A60; color: #fff; }
</style>
