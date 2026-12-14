#!/usr/bin/env python3
"""Generate the README section headings in the dashboard's look.

Usage: python3 scripts/readme-headings.py . docs/images/headings [set]
The set is "probeglass" (default) or "homeassistant", for the README of
J000K3R/probeglass-homeassistant: every ProbeGlass repo draws its headings here,
so they all look alike. The font is embedded, so the headings look the same on
GitHub for everyone.
"""
import base64, os, sys, html

repo = sys.argv[1]
out = sys.argv[2]
which = sys.argv[3] if len(sys.argv) > 3 else 'probeglass'
os.makedirs(out, exist_ok=True)
font = base64.b64encode(open(os.path.join(repo, 'internal/web/assets/fonts/bricolage-grotesque.woff2'), 'rb').read()).decode()

ICONS = {
  'look': '<path d="M12 3a9 9 0 1 0 0 18c1.1 0 1.6-.8 1.6-1.6 0-.5-.2-.8-.5-1.2-.3-.4-.5-.7-.5-1.2 0-.9.7-1.6 1.6-1.6H16a5 5 0 0 0 5-5c0-4-4-7.4-9-7.4Z"/><circle cx="7.5" cy="11" r="1.2"/><circle cx="10.5" cy="7" r="1.2"/><circle cx="15.5" cy="7.5" r="1.2"/>',
  'widgets': '<rect x="3" y="3" width="7" height="7" rx="1.5"/><rect x="14" y="3" width="7" height="7" rx="1.5"/><rect x="3" y="14" width="7" height="7" rx="1.5"/><rect x="14" y="14" width="7" height="7" rx="1.5"/>',
  'monitor': '<path d="M3 12h4l3-8 4 16 3-8h4"/>',
  'channels': '<path d="M6 8a6 6 0 1 1 12 0c0 7 3 9 3 9H3s3-2 3-9"/><path d="M10.3 21a1.9 1.9 0 0 0 3.4 0"/>',
  'status': '<circle cx="18" cy="5" r="3"/><circle cx="6" cy="12" r="3"/><circle cx="18" cy="19" r="3"/><path d="m8.6 13.5 6.8 4M15.4 6.5l-6.8 4"/>',
  'backup': '<rect x="2" y="3" width="20" height="5" rx="1.5"/><path d="M4 8v11a2 2 0 0 0 2 2h12a2 2 0 0 0 2-2V8M10 12h4"/>',
  'help': '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="4"/><path d="m4.9 4.9 4.3 4.3M14.8 14.8l4.3 4.3M14.8 9.2l4.3-4.3M4.9 19.1l4.3-4.3"/>',
  'shield': '<path d="M12 3 4.5 6v5.5c0 4.6 3.2 8.4 7.5 9.5 4.3-1.1 7.5-4.9 7.5-9.5V6Z"/><path d="m9 12 2.2 2.2L15.5 10"/>',
  'home': '<path d="m3 11 9-8 9 8v9a1 1 0 0 1-1 1h-5v-6H9v6H4a1 1 0 0 1-1-1Z"/>',
  'server': '<rect x="3" y="4" width="18" height="7" rx="2"/><rect x="3" y="13" width="18" height="7" rx="2"/><path d="M7 7.5h.01M7 16.5h.01"/>',
  'sliders': '<path d="M4 6h9M17 6h3M4 12h3M11 12h9M4 18h11M19 18h1"/><circle cx="15" cy="6" r="2"/><circle cx="9" cy="12" r="2"/><circle cx="17" cy="18" r="2"/>',
  'code': '<path d="m8 7-5 5 5 5M16 7l5 5-5 5M13.5 4l-3 16"/>',
  'rocket': '<path d="M12 15c-1.5-1.5-3-3-3-3 1.5-5 5-8.5 11-9-.5 6-4 9.5-9 11Z"/><path d="M9 12H5l2.5-3.5H11M12 15v4l3.5-2.5V13"/><path d="M6.5 15.5C5 17 5 19 5 19s2 0 3.5-1.5"/>',
  'gauge': None,
  'scale': '<path d="M12 3v18M7 21h10M5 7h14M5 7l-3 7a3.5 3.5 0 0 0 6 0ZM19 7l-3 7a3.5 3.5 0 0 0 6 0Z"/>',
  'question': '<circle cx="12" cy="12" r="9"/><path d="M9.5 9.5a2.6 2.6 0 0 1 5 .9c0 1.7-2.5 2.2-2.5 3.6M12 17h.01"/>',
}
GAUGE = ('<g fill="none" stroke-width="3.6" stroke-linecap="round" transform="scale(1.2)">'
  '<path d="M6.3 22.5A11.5 11.5 0 0 1 7.6 8.6" stroke="{c}" opacity=".35"/>'
  '<path d="M11.3 5.6A11.5 11.5 0 0 1 20.7 5.6" stroke="{c}" opacity=".65"/>'
  '<path d="M24.4 8.6A11.5 11.5 0 0 1 25.7 22.5" stroke="{c}"/>'
  '<path d="M16 19.5 21.2 12.4" stroke="#eaf0f8" stroke-width="3"/>'
  '<circle cx="16" cy="19.5" r="3.1" fill="#3ddc97" stroke="none"/></g>')

# slug, title, subline, icon, colour, lamps (ok/warn/down/paused per lamp)
SETS = {'probeglass': [
  ('looks', 'What it looks like', 'The real dashboard, filled with demo data', 'look', '#8fb4ff', 'ooooo'),
  ('features', 'What it does', 'Everything ships in the one image', 'widgets', '#5cc8ff', 'oooooo'),
  ('sensors', 'Sensors', 'What it can check, and how it decides up or down', 'monitor', '#3ddc97', 'oooxo'),
  ('alerts', 'Alerts', 'Nine channels, picked per sensor', 'channels', '#ffb547', 'owx'),
  ('install', 'Install', 'MOS Hub, Docker Compose or one docker run', 'rocket', '#3ddc97', 'ooo'),
  ('why', 'Why another monitor?', 'Small enough to forget it is running', 'question', '#9eabc0', 'owo'),
  ('docs', 'Documentation', 'Everything this page leaves out', 'help', '#7ee0c8', 'oooo'),
  ('security', 'Security', 'Hardened by default, and it checks itself', 'shield', '#ff8f7a', 'ooo'),
  ('status', 'Status', 'Where it stands and where it is going', 'gauge', '#8fb4ff', 'oow'),
  ('development', 'Development', 'Build it, test it, send a change', 'code', '#9eabc0', 'ooo'),
  ('license', 'License', 'MIT, with no tier above it', 'scale', '#9eabc0', 'o'),
], 'homeassistant': [
  ('get', 'What you get', 'Every ProbeGlass sensor as a device in Home Assistant', 'widgets', '#5cc8ff', 'oooooo'),
  ('requirements', 'Requirements', 'ProbeGlass 0.5.0 and a current Home Assistant', 'sliders', '#8fb4ff', 'oo'),
  ('install', 'Install', 'Search for ProbeGlass in HACS', 'rocket', '#3ddc97', 'ooo'),
  ('automation', 'Example automation', 'Hear about it when the NAS goes quiet', 'channels', '#ffb547', 'owx'),
  ('how', 'How it works', 'One read-only call every 30 seconds', 'monitor', '#7ee0c8', 'oooo'),
  ('related', 'The ProbeGlass family', 'The monitor, its website, demo and documentation', 'home', '#8fb4ff', 'ooo'),
  ('development', 'Development', 'Lint, format and test', 'code', '#9eabc0', 'ooo'),
  ('license', 'License', 'MIT, with no tier above it', 'scale', '#9eabc0', 'o'),
]}
SECTIONS = SETS[which]
LAMP = {'o': '#3ddc97', 'w': '#ffb547', 'x': '#ff6b6b', 'p': '#7d8899'}

W, H = 1280, 132
for slug, title, sub, icon, col, lamps in SECTIONS:
    if icon == 'gauge':
        # The gauge's centre is (16, 14) in its own 32-unit box; put it at the tile's centre (36, 36).
        glyph = f'<g transform="translate(16.8 19.2)">{GAUGE.format(c=col)}</g>'
    else:
        # A 24-unit icon at 1.5x is 36 wide; (72 - 36) / 2 = 18 centres it in the 72-unit tile.
        glyph = (f'<g transform="translate(18 18) scale(1.5)" fill="none" stroke="{col}" stroke-width="1.8" '
                 f'stroke-linecap="round" stroke-linejoin="round">{ICONS[icon]}</g>')
    n = len(lamps)
    lx0 = W - 48 - n * 30
    lamp_svg = ''.join(
        f'<rect x="{lx0 + i*30}" y="56" width="20" height="20" rx="6" fill="{LAMP[c]}"/>'
        f'<rect x="{lx0 + i*30 - 4}" y="52" width="28" height="28" rx="9" fill="{LAMP[c]}" opacity=".16"/>'
        for i, c in enumerate(lamps))
    t, s = html.escape(title), html.escape(sub)
    svg = f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="{t}">
  <style>@font-face{{font-family:"PG Display";src:url(data:font/woff2;base64,{font}) format("woff2");font-weight:200 800}}
  .t{{font-family:"PG Display",ui-sans-serif,system-ui,-apple-system,"Segoe UI",Roboto,Arial,sans-serif}}</style>
  <defs>
    <radialGradient id="g" cx="4%" cy="0%" r="60%"><stop offset="0" stop-color="{col}" stop-opacity=".26"/><stop offset="1" stop-color="{col}" stop-opacity="0"/></radialGradient>
    <linearGradient id="e" x1="0" y1="0" x2="1" y2="0"><stop offset="0" stop-color="{col}" stop-opacity=".9"/><stop offset=".35" stop-color="{col}" stop-opacity="0"/></linearGradient>
    <clipPath id="r"><rect width="{W}" height="{H}" rx="24"/></clipPath>
  </defs>
  <g clip-path="url(#r)">
    <rect width="{W}" height="{H}" fill="#0d1220"/>
    <rect width="{W}" height="{H}" fill="url(#g)"/>
    <rect y="{H-3}" width="{W}" height="3" fill="url(#e)"/>
  </g>
  <rect x=".5" y=".5" width="{W-1}" height="{H-1}" rx="23.5" fill="none" stroke="#a0b2d2" stroke-opacity=".16"/>
  <g transform="translate(32 30)">
    <rect width="72" height="72" rx="20" fill="{col}" fill-opacity=".14" stroke="{col}" stroke-opacity=".35"/>
    {glyph}
  </g>
  <text class="t" x="130" y="72" font-size="46" font-weight="720" fill="#eaf0f8" letter-spacing="-1.2">{t}</text>
  <text class="t" x="131" y="104" font-size="21" font-weight="420" fill="#9eabc0">{s}</text>
  {lamp_svg}
</svg>
'''
    open(os.path.join(out, f'{slug}.svg'), 'w').write(svg)
    print(slug, len(svg)//1024, 'KB')
