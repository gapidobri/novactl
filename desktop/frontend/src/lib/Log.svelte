<script lang="ts">
  import type { wall } from '../../wailsjs/go/models'
  let { s }: { s: wall.State } = $props()
</script>

<div class="log">
  <div class="panel-title">Log</div>
  <div class="list">
    {#each s.log as e, i (s.log.length - i)}
      <div class="row"><span class="dim">{e.time}</span><span class={e.level === 'error' ? 'err' : e.level}>{e.text}</span></div>
    {/each}
  </div>
</div>

<style>
  .log { flex: 1 1 280px; min-width: 0; display: flex; flex-direction: column; }
  .list { flex: 1; overflow-y: auto; }
  .row { display: grid; grid-template-columns: 64px 1fr; min-height: 24px; padding: 3px 10px; border-bottom: 1px solid #222224; user-select: text; -webkit-user-select: text; }
</style>
