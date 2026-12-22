<script lang="ts">
  // The layout being edited, drawn over the viewer.
  import { ui } from './wall.svelte'
  import { draft, portFill } from './draft.svelte'

  let { scale, locked }: { scale: number, locked: boolean } = $props()
  let box: HTMLDivElement
  let last = -1 // the cabinet the stroke is on; -1 = not drawing

  const w = $derived(draft.cabW * scale)
  const h = $derived(draft.cabH * scale)
  const small = $derived(Math.min(w, h))
  const x = (cell: number) => (cell % draft.cols + 0.5) * w
  const y = (cell: number) => (Math.floor(cell / draft.cols) + 0.5) * h
  const id = (slot: { port: number, card: number }) => `${slot.port}.${String(slot.card).padStart(2, '0')}`

  function at(e: PointerEvent) {
    const b = box.getBoundingClientRect()
    const c = Math.floor((e.clientX - b.left) / w)
    const r = Math.floor((e.clientY - b.top) / h)
    return c < 0 || r < 0 || c >= draft.cols || r >= draft.rows ? -1 : r * draft.cols + c
  }
  function down(e: PointerEvent) {
    if (!draft.drawing || locked || e.button !== 0) return
    const cell = at(e)
    if (cell < 0) return
    box.setPointerCapture(e.pointerId)
    draft.press(cell)
    last = cell
  }
  function move(e: PointerEvent) {
    if (last < 0) return
    const to = at(e)
    // A fast pointer skips cabinets: go through the ones in between.
    while (to >= 0 && last !== to) {
      const dc = to % draft.cols - last % draft.cols
      const dr = Math.floor(to / draft.cols) - Math.floor(last / draft.cols)
      last += Math.abs(dc) >= Math.abs(dr) ? Math.sign(dc) : Math.sign(dr) * draft.cols
      draft.draw(last)
    }
  }
  function click(e: MouseEvent, cell: number) {
    if (draft.drawing) {
      if (e.detail === 0 && !locked) draft.press(cell) // from the keyboard
      return
    }
    const slot = draft.slots.get(cell)
    if (!slot) return
    draft.port = slot.port
    ui.selected = id(slot)
  }
</script>

<!-- svelte-ignore a11y_no_static_element_interactions -->
<div class={['wall', { drawing: draft.drawing && !locked }]} bind:this={box} style:width="{draft.cols * w}px" style:height="{draft.rows * h}px"
  onpointerdown={down} onpointermove={move} onpointerup={() => (last = -1)} onpointercancel={() => (last = -1)}>
  {#each { length: draft.cols * draft.rows }, cell (cell)}
    {const slot = $derived(draft.slots.get(cell))}
    <button class={['tile', { free: !slot, sel: !!slot && !draft.drawing && ui.selected === id(slot) }]}
      aria-label={slot ? `Cabinet ${id(slot)}` : `Row ${Math.floor(cell / draft.cols) + 1}, column ${cell % draft.cols + 1}, no port`}
      style:background={slot && portFill[slot.port - 1]} style:left="{x(cell) - w / 2}px" style:top="{y(cell) - h / 2}px" style:width="{w - 1}px" style:height="{h - 1}px"
      onclick={(e) => click(e, cell)}>{#if slot && small >= 34}{id(slot)}{/if}</button>
  {/each}
  <svg aria-hidden="true" width={draft.cols * w} height={draft.rows * h}>
    {#each draft.paths as path, i (i)}
      {#if path.length}
        <g class={{ current: draft.port === i + 1 }}>
          <polyline points={path.map((c) => `${x(c)},${y(c)}`).join(' ')} />
          <circle cx={x(path[0])} cy={y(path[0])} r={Math.min(5, small / 5)} />
        </g>
      {/if}
    {/each}
  </svg>
</div>

<style>
  .wall { position: relative; flex: none; margin: auto; }
  .drawing { touch-action: none; }
  .drawing, .drawing .tile { cursor: crosshair; }
  .tile { position: absolute; padding: 4px 5px; border: 0; border-radius: 0; overflow: hidden; display: flex; align-items: flex-start; font-size: 11px; font-weight: 600; color: var(--bright); }
  .tile:active:not(:disabled) { color: var(--bright); }
  .free { background: none !important; border: 1px dashed #55555A; }
  .sel { box-shadow: inset 0 0 0 2px var(--bright); }
  svg { position: absolute; inset: 0; pointer-events: none; }
  polyline { fill: none; stroke: var(--bright); stroke-width: 1.5; stroke-opacity: .4; stroke-linejoin: round; }
  circle { fill: var(--bright); fill-opacity: .5; }
  .current polyline { stroke-opacity: .95; }
  .current circle { fill-opacity: 1; }
</style>
