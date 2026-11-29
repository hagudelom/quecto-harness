<script lang="ts">
  import type { Component, Snippet } from "svelte";

  let { icon: Icon, title, description, children }: {
    icon: Component<{ size: number }>;
    title: string;
    description: string;
    children?: Snippet;
  } = $props();
</script>

<div class="dock-empty" class:with-action={!!children}>
  <div class="dock-empty-icon"><Icon size={21} /></div>
  <h3>{title}</h3>
  <p>{description}</p>
  {@render children?.()}
</div>

<style>
  .with-action { padding: 24px 0 16px; }
  .with-action p { max-width: none; }
</style>
