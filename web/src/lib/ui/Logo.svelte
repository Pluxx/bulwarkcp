<script lang="ts">
  /** The mark: a B with two blocks in its openings. Drawn on a 28 px grid; static/favicon.svg is the same drawing. */
  let { class: classes = 'size-7' }: { class?: string } = $props();
</script>

<svg viewBox="0 0 28 28" class="shrink-0 {classes}" aria-hidden="true" focusable="false">
  <path d="M6 0h16a6 6 0 0 1 6 6v16a6 6 0 0 1-6 6H6a6 6 0 0 1-6-6V6a6 6 0 0 1 6-6z" fill="var(--o-brand)" />
  <path d="M6 6h14v7h2v9H6z" fill="#fff" />
  <path d="M10 9h6v3h-6zM10 15h8v4h-8z" fill="#d9667a" />
</svg>
