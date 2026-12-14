tailwind.config = {
  darkMode: 'class',
  theme: {
    extend: {
      colors: {
        unjessBg: 'var(--bg, #171719)',
        unjessSidebar: 'var(--bg, #171719)',
        unjessCard: 'var(--pad, #202023)',
        unjessCardHover: 'var(--pad-hover, #27272b)',
        unjessBorder: 'var(--divider, rgba(255, 255, 255, 0.07))',
        unjessBorderActive: 'rgba(255, 255, 255, 0.16)',
        unjessEmerald: 'var(--fg, #f1efe9)',
        unjessTeal: 'var(--fg-secondary, #a4a19b)',
        unjessCyan: 'var(--fg, #f1efe9)',
        unjessAccent: 'var(--fg, #f1efe9)',
        unjessMuted: 'var(--fg-muted, #73706b)',
        slate: {
          50: '#f5f3ef',
          100: '#efede8',
          200: '#e2dfd8',
          300: '#c7c3ba',
          400: '#a4a19b',
          500: '#73706b',
          600: '#59554e',
          700: '#35353a',
          800: '#27272b',
          900: '#202023',
          950: '#111113',
        },
      },
      fontFamily: {
        sans: ['Inter', '-apple-system', 'BlinkMacSystemFont', '"Segoe UI"', 'sans-serif'],
        mono: ['"JetBrains Mono"', '"Cascadia Code"', 'Consolas', 'monospace'],
      }
    }
  }
}
