(function () {
  const root = document.documentElement;
  const saved = localStorage.getItem('testo-theme');
  if (saved === 'light' || saved === 'dark') {
    root.setAttribute('data-theme', saved);
  }

  const themeBtn = document.getElementById('theme-toggle');
  if (themeBtn) {
    const syncIcon = () => {
      const light = root.getAttribute('data-theme') === 'light';
      themeBtn.textContent = light ? '☾' : '☀';
      themeBtn.setAttribute('aria-label', light ? 'Switch to dark mode' : 'Switch to light mode');
    };
    syncIcon();
    themeBtn.addEventListener('click', () => {
      const next = root.getAttribute('data-theme') === 'light' ? 'dark' : 'light';
      root.setAttribute('data-theme', next);
      localStorage.setItem('testo-theme', next);
      syncIcon();
    });
  }

  const menuBtn = document.getElementById('menu-toggle');
  const navLinks = document.getElementById('nav-links');
  if (menuBtn && navLinks) {
    menuBtn.addEventListener('click', () => navLinks.classList.toggle('open'));
  }

  // Copy buttons for code blocks
  document.querySelectorAll('.copy-btn').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const pre = btn.closest('.code-block')?.querySelector('pre');
      if (!pre) return;
      try {
        await navigator.clipboard.writeText(pre.textContent);
        const orig = btn.textContent;
        btn.textContent = 'Copied!';
        setTimeout(() => (btn.textContent = orig), 1400);
      } catch {
        btn.textContent = 'Error';
      }
    });
  });

  // Docs sidebar search filter
  const searchInput = document.getElementById('docs-search');
  if (searchInput) {
    const links = Array.from(document.querySelectorAll('.sidebar a'));
    searchInput.addEventListener('input', () => {
      const q = searchInput.value.trim().toLowerCase();
      links.forEach((a) => {
        a.style.display = !q || a.textContent.toLowerCase().includes(q) ? 'block' : 'none';
      });
    });
  }

  // Highlight active section in docs sidebar
  const sideLinks = Array.from(document.querySelectorAll('.sidebar a[href^="#"]'));
  if (sideLinks.length && 'IntersectionObserver' in window) {
    const byId = new Map(sideLinks.map((a) => [a.getAttribute('href').slice(1), a]));
    const obs = new IntersectionObserver(
      (entries) => {
        for (const entry of entries) {
          if (entry.isIntersecting && byId.has(entry.target.id)) {
            sideLinks.forEach((a) => a.classList.remove('active'));
            byId.get(entry.target.id).classList.add('active');
          }
        }
      },
      { rootMargin: '-20% 0px -65% 0px', threshold: 0.01 }
    );
    byId.forEach((_, id) => {
      const el = document.getElementById(id);
      if (el) obs.observe(el);
    });
  }
})();
