<script lang="ts">
  /** The mark: a B built from blocks, like a wall. Drawn on a 28 px grid; static/favicon.svg is the same drawing. */
  let { class: classes = 'size-7' }: { class?: string } = $props();
</script>

<svg viewBox="0 0 28 28" class="shrink-0 {classes}" aria-hidden="true" focusable="false">
  <path d="M6 0h16a6 6 0 0 1 6 6v16a6 6 0 0 1-6 6H6a6 6 0 0 1-6-6V6a6 6 0 0 1 6-6z" fill="var(--o-brand)" />
  <path d="M6 6h4v16H6zM12 12h10v4H12z" fill="#fff" />
  <path d="M12 6h8v4h-8zM12 18h10v4H12z" fill="#f7c3cb" />
</svg>
