#!/usr/bin/env python3
"""The live demo and MOS Hub cards for the README, the website and the docs.

Usage: python3 scripts/readme-cards.py . docs/images/headings
Copy live-demo.svg and mos-hub-card.svg to probeglass-website/site/img and
probeglass-docs/static/img after a change, so all three stay the same.
"""
import base64, os, sys
repo, out = sys.argv[1], sys.argv[2]
font = base64.b64encode(open(os.path.join(repo, 'internal/web/assets/fonts/bricolage-grotesque.woff2'), 'rb').read()).decode()
W, H = 600, 150

def card(slug, label, kicker, title, sub, col, art):
    svg = f'''<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="{label}">
  <style>@font-face{{font-family:"PG Display";src:url(data:font/woff2;base64,{font}) format("woff2");font-weight:200 800}}
  .t{{font-family:"PG Display",ui-sans-serif,system-ui,-apple-system,"Segoe UI",Roboto,Arial,sans-serif}}</style>
  <defs>
    <radialGradient id="g" cx="100%" cy="0%" r="80%"><stop offset="0" stop-color="{col}" stop-opacity=".30"/><stop offset="1" stop-color="{col}" stop-opacity="0"/></radialGradient>
    <clipPath id="r"><rect width="{W}" height="{H}" rx="26"/></clipPath>
  </defs>
  <g clip-path="url(#r)"><rect width="{W}" height="{H}" fill="#0d1220"/><rect width="{W}" height="{H}" fill="url(#g)"/></g>
  <rect x="1" y="1" width="{W-2}" height="{H-2}" rx="25" fill="none" stroke="{col}" stroke-opacity=".55" stroke-width="2"/>
  <text class="t" x="36" y="50" font-size="18" font-weight="500" fill="{col}">{kicker}</text>
  <text class="t" x="35" y="94" font-size="44" font-weight="740" fill="#eaf0f8" letter-spacing="-1.2">{title}</text>
  <text class="t" x="36" y="124" font-size="18" font-weight="420" fill="#9eabc0">{sub}</text>
  {art}
</svg>
'''
    open(os.path.join(out, slug + '.svg'), 'w').write(svg)

# Live demo: a small glass panel with a rack of lamps and a latency curve.
lamps = ''.join(f'<rect x="{22+i*26}" y="24" width="18" height="18" rx="5" fill="{c}"/>' for i, c in enumerate(['#3ddc97','#3ddc97','#ff6b6b','#3ddc97','#ffb547','#3ddc97']))
demo_art = f'''<g transform="translate(372 26)">
    <rect width="196" height="98" rx="18" fill="#ffffff" fill-opacity=".05" stroke="#a0b2d2" stroke-opacity=".22"/>
    {lamps}
    <path d="M22 78 L44 70 L62 74 L80 58 L98 66 L116 52 L134 60 L152 46 L174 54" fill="none" stroke="#8fb4ff" stroke-width="3" stroke-linecap="round" stroke-linejoin="round"/>
    <circle cx="174" cy="54" r="5" fill="#8fb4ff"/>
  </g>'''
card('live-demo', 'Open the live demo', '● Try it in your browser', 'Live demo', 'The real dashboard, no install', '#3ddc97', demo_art)

# MOS Hub: the hub cube beside the ProbeGlass gauge.
hub_art = '''<g transform="translate(400 22)">
    <rect width="168" height="106" rx="20" fill="#ffffff" fill-opacity=".05" stroke="#a0b2d2" stroke-opacity=".22"/>
    <g transform="translate(22 25) scale(2.5)" fill="none" stroke="#8fb4ff" stroke-width="1.6" stroke-linejoin="round" stroke-linecap="round">
      <path d="M11 1.5 20 6.5v9L11 20.5 2 15.5v-9Z"/><path d="M2 6.5 11 11.5l9-5M11 11.5v9"/>
    </g>
    <g transform="translate(104 34) scale(1.5)" fill="none" stroke-width="3.6" stroke-linecap="round">
      <path d="M6.3 22.5A11.5 11.5 0 0 1 7.6 8.6" stroke="#8fb4ff" opacity=".35"/>
      <path d="M11.3 5.6A11.5 11.5 0 0 1 20.7 5.6" stroke="#8fb4ff" opacity=".65"/>
      <path d="M24.4 8.6A11.5 11.5 0 0 1 25.7 22.5" stroke="#8fb4ff"/>
      <path d="M16 19.5 21.2 12.4" stroke="#eaf0f8" stroke-width="3"/>
      <circle cx="16" cy="19.5" r="3.1" fill="#3ddc97" stroke="none"/>
    </g>
  </g>'''
card('mos-hub-card', 'Install it from the MOS Hub', '↓ One-click install on MOS', 'MOS Hub', 'Nothing to prepare by hand', '#8fb4ff', hub_art)
