<script lang="ts">
	import { formatCount } from './format';

	let { start = 0 }: { start?: number } = $props();
	let count = $state(start);

	function increment(): void {
		count += 1;
	}
</script>

<button onclick={increment}>
	{formatCount(count)}
</button>
