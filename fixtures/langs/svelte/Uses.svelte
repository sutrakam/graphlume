<script lang="ts">
  import { onMount } from 'svelte'

  function twice(n: number) {
    return n * 2
  }

  function run() {
    return twice(2)
  }

  onMount(run)
</script>
