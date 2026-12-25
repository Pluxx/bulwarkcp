/* Runs before the first paint, so the page never flashes in the wrong theme. Keep in step with src/lib/theme.svelte.ts and motion.svelte.ts. */
(function () {
  var theme = '';
  try { theme = localStorage.getItem('bcp.theme') || ''; } catch (e) { /* storage blocked */ }
  if (theme !== 'light' && theme !== 'dark') theme = matchMedia('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
  document.documentElement.setAttribute('data-theme', theme);
  var motion = '';
  try { motion = localStorage.getItem('bcp.motion') || ''; } catch (e) { /* storage blocked */ }
  if (motion !== 'on' && motion !== 'off') motion = matchMedia('(prefers-reduced-motion: reduce)').matches ? 'off' : 'on';
  document.documentElement.setAttribute('data-motion', motion);
})();
