<script lang="ts">
  import { onMount } from 'svelte'
  import { start, wallState } from './lib/wall.svelte'
  import { ui } from './lib/wall.svelte'
  import Header from './lib/Header.svelte'
  import Cards from './lib/Cards.svelte'
  import Viewer from './lib/Viewer.svelte'
  import Monitoring from './lib/Monitoring.svelte'
  import Log from './lib/Log.svelte'
  import Config from './lib/Config.svelte'
  import Brightness from './lib/Brightness.svelte'

  onMount(start)
  const s = $derived(wallState.state)
</script>

{#if s}
  <div class="app">
    <Header {s} />
    <div class="middle">
      {#if ui.cards}<Cards {s} />{/if}
      <Viewer {s} />
    </div>
    <section>
      {#if s.config}
        <Config {s} />
      {:else}
        <Monitoring {s} />
        <Log {s} />
      {/if}
      <Brightness {s} />
    </section>
  </div>
{/if}

<style>
  .app { height: 100%; display: flex; flex-direction: column; }
  .middle { flex: 1; min-height: 0; display: flex; }
  section { flex: none; height: 250px; display: flex; background: var(--panel); border-top: 1px solid var(--line); }
</style>
