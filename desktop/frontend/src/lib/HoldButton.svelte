<script lang="ts">
  import { onDestroy } from 'svelte'

  let { label, icon, active, danger = false, disabled = false, onheld }: {
    label: string, icon: string, active: boolean, danger?: boolean, disabled?: boolean, onheld: () => void
  } = $props()

  const HOLD_MS = 1000
  const TURN = 2 * Math.PI * 5.5
  let progress = $state<number | null>(null)
  let frame = 0

  function begin() {
    if (active || disabled || progress !== null) return
    const t0 = performance.now()
    progress = 0
    const step = () => {
      if (disabled) return end()
      progress = Math.min(1, (performance.now() - t0) / HOLD_MS)
      if (progress < 1) {
        frame = requestAnimationFrame(step)
        return
      }
      end()
      onheld()
    }
    frame = requestAnimationFrame(step)
  }
  function end() {
    cancelAnimationFrame(frame)
    progress = null
  }
  function keydown(e: KeyboardEvent) {
    if (e.key !== ' ' && e.key !== 'Enter') return
    e.preventDefault()
    if (!e.repeat) begin()
  }
  onDestroy(end)
</script>

<svelte:window onblur={end} />

<button class={{ on: active, danger }} {disabled} aria-pressed={active} aria-label="{label} (hold)"
  onpointerdown={(e) => { if (e.button === 0) begin() }} onpointerup={end} onpointerleave={end} onpointercancel={end}
  onkeydown={keydown} onkeyup={end} onblur={end}>
  {#if progress === null}
    <svg aria-hidden="true" width="12" height="12" viewBox="0 0 10 10"><path d={icon} fill="currentColor" /></svg>
  {:else}
    <svg aria-hidden="true" width="12" height="12" viewBox="0 0 14 14" fill="none" stroke="currentColor" stroke-width="2">
      <circle cx="7" cy="7" r="5.5" stroke-opacity=".3" />
      <circle cx="7" cy="7" r="5.5" transform="rotate(-90 7 7)" stroke-dasharray="{TURN * progress} {TURN}" />
    </svg>
  {/if}{label}
</button>

<style>
  button { height: 30px; padding: 0 12px; display: flex; align-items: center; gap: 6px; touch-action: none; }
  button:active:not(:disabled):not(.on) { background: linear-gradient(#3A3A3D, #313134); color: var(--text); }
  .on, .on:active:not(:disabled) { background: #5A5A60; color: #fff; }
  .on.danger, .on.danger:active:not(:disabled) { background: var(--err); color: #fff; }
</style>
