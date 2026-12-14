(function () {
  try {
    var saved = localStorage.getItem('tkg.theme');
    var prefersDark =
      typeof window.matchMedia === 'function' && window.matchMedia('(prefers-color-scheme: dark)').matches;
    var mode =
      saved === 'dark' || saved === 'light'
        ? saved
        : saved === 'system'
          ? (prefersDark ? 'dark' : 'light')
          : 'light';
    var meta = document.querySelector('meta[name="color-scheme"]');
    if (meta) {
      meta.setAttribute('content', saved === 'dark' || saved === 'light' ? saved : 'light dark');
    }
    document.documentElement.classList.toggle('dark', mode === 'dark');
    document.documentElement.dataset.theme = mode;
  } catch (e) {
    /* ignore storage errors */
  }
})();
