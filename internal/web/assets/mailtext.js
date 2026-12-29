/**
 * What the mail editor shows, as the text a channel keeps.
 *
 * The server turns that text into the mail (internal/notify/mail_markdown.go), also
 * for the editor. This is the way back, and only that: there is no second renderer
 * here that could disagree with the first.
 */

const BLOCKS = 'P,DIV,H1,H2,H3,UL,OL,LI,HR,BLOCKQUOTE';
const FONT_SIZES = [0, 10, 13, 16, 18, 24, 32, 48]; // what <font size> means to a browser

const isBlock = (node) => node.nodeType === 1 && node.matches(BLOCKS);
const words = (text) => text.replace(/[\u200b\ufeff]/g, '').replace(/[\s\u00a0]+/g, ' ');
/** Where a message is not a page, a space is one that somebody typed. */
const typed = (text) => text.replace(/[\u200b\ufeff]/g, '').replace(/\u00a0/g, ' ');

/** hex is a CSS colour as #rrggbb, or '' for one that is not plain. */
export function hex(colour) {
  if (/^#[0-9a-f]{6}$/i.test(colour)) return colour.toLowerCase();
  const m = /^rgb\((\d+), (\d+), (\d+)\)$/.exec(colour || '');
  return m ? `#${m.slice(1).map((n) => Number(n).toString(16).padStart(2, '0')).join('')}` : '';
}

/** plainText is a line without formatting: a subject, a headline, a button. */
export function plainText(region) {
  let out = '';
  const walk = (node) => {
    if (node.nodeType === 3) out += node.data;
    else if (node.dataset?.src) out += node.dataset.src;
    else if (node.nodeName === 'BR') out += ' ';
    else node.childNodes.forEach(walk);
  };
  walk(region);
  return words(out).trim();
}

/** richText is a region with paragraphs, lists and pictures. */
export function richText(region) {
  const base = region.ownerDocument.defaultView.getComputedStyle(region);
  const usual = { colour: hex(base.color), size: 0 };
  const probe = region.ownerDocument.createElement('p');
  region.append(probe);
  usual.size = Math.round(parseFloat(region.ownerDocument.defaultView.getComputedStyle(probe).fontSize));
  probe.remove();

  const parts = [];
  let loose = []; // inline content that stands in no paragraph
  const close = () => {
    if (loose.some((n) => n.nodeType === 1 || words(n.data).trim())) parts.push(paragraph(loose, '', '', usual));
    loose = [];
  };
  const walk = (parent) => {
    for (const node of parent.childNodes) {
      if (node.nodeType !== 1 && node.nodeType !== 3) continue;
      if (node.dataset?.src && isBlock(node)) {
        close();
        parts.push(node.dataset.src);
      } else if (!isBlock(node)) loose.push(node);
      else {
        close();
        if (node.nodeName === 'HR') parts.push('---');
        else if (node.matches('UL,OL')) parts.push(list(node, usual));
        else if (node.querySelector(BLOCKS)) { walk(node); close(); } else {
          const level = /^H[123]$/.test(node.nodeName) ? `${'#'.repeat(Number(node.nodeName[1]))} ` : '';
          parts.push(paragraph([...node.childNodes], level, side(node), usual));
        }
      }
    }
  };
  walk(region);
  close();
  // An empty paragraph between two others is a gap somebody wanted. One at an edge is
  // only the place to write in.
  const edge = (text) => text === '' || text === undefined;
  while (parts.length && edge(parts[0])) parts.shift();
  while (parts.length && edge(parts.at(-1))) parts.pop();
  return parts.map((text, i) => {
    if (text) return text;
    return /^%(FACTS|REPORT)%$/.test(parts[i - 1]) || /^%(FACTS|REPORT)%$/.test(parts[i + 1]) ? null : '\u00a0';
  }).filter((text) => text !== null).join('\n\n')
    // One that was just inserted stands in a line of words. It is a table, so it gets its own.
    .replace(/\s*(%(?:FACTS|REPORT)%)\s*/g, '\n\n$1\n\n').trim();
}

/**
 * chatText is a message for a chat: lines, with the little formatting a chat has.
 * internal/notify/chat.go reads it.
 */
export function chatText(region) {
  const lines = [];
  let loose = [];
  const close = () => {
    if (!loose.length) return;
    const found = inline(loose, null);
    // The break a browser leaves at the end of a line is not one more line.
    if (found.length > 1 && !found.at(-1)) found.pop();
    lines.push(...found);
    loose = [];
  };
  const walk = (parent) => {
    for (const node of parent.childNodes) {
      if (!isBlock(node)) { if (node.nodeType === 1 || node.nodeType === 3) loose.push(node); continue; }
      close();
      if (node.querySelector(BLOCKS)) walk(node);
      else loose = [...node.childNodes];
      if (!loose.length && !node.childNodes.length) lines.push('');
      close();
    }
  };
  walk(region);
  close();
  return lines.map((line) => line.trimEnd()).join('\n').trim();
}

const side = (el) => {
  const align = el.style.textAlign || el.getAttribute('align');
  return align === 'center' ? '{centre} ' : align === 'right' ? '{right} ' : '';
};

function paragraph(nodes, level, align, usual) {
  const lines = inline(nodes, usual);
  if (!lines.some(Boolean)) return '';
  if (level) return align + level + lines.filter(Boolean).join(' ');
  return align + lines.map((line) => (align && line === lines[0] ? line : startOfLine(line))).join('\n');
}

function list(el, usual) {
  const items = [...el.querySelectorAll('li')].map((li) => inline([...li.childNodes].filter((n) => !n.matches?.('UL,OL')), usual).filter(Boolean).join(' '));
  const align = side(el) || (el.querySelector('li') ? side(el.querySelector('li')) : '');
  return items.filter(Boolean).map((item, i) => (i ? '' : align) + (el.nodeName === 'OL' ? `${i + 1}. ` : '- ') + item).join('\n');
}

/** startOfLine keeps words that look like the beginning of a list or heading words. */
const startOfLine = (line) => line.replace(/^(?=[-#]|\{(?!\{))/, '\\').replace(/^(\d{1,3})\.(?=\s)/, '$1\\.');

const escape = (text) => text.replace(/[\\*[\]]/g, '\\$&');

/** marksOf reads the formatting of a node from everything it stands in. */
function marksOf(node, usual) {
  const m = { bold: null, italic: null, underline: false, strike: false, code: false, colour: '', background: '', size: 0, href: '' };
  for (let el = node.nodeType === 1 ? node : node.parentElement; el && !el.dataset.region && !isBlock(el); el = el.parentElement) {
    const { nodeName: tag, style } = el;
    const weight = style.fontWeight || (/^(B|STRONG)$/.test(tag) ? '700' : '');
    if (weight && m.bold === null) m.bold = weight === 'bold' || Number(weight) >= 600;
    const slant = style.fontStyle || (/^(I|EM)$/.test(tag) ? 'italic' : '');
    if (slant && m.italic === null) m.italic = slant === 'italic';
    const line = style.textDecorationLine || style.textDecoration;
    if (tag === 'U' || /underline/.test(line)) m.underline = true;
    if (/^(S|STRIKE|DEL)$/.test(tag) || /line-through/.test(line)) m.strike = true;
    if (tag === 'A') m.href ||= el.dataset.href || el.getAttribute('href') || '';
    if (tag === 'CODE') m.code = true;
    if (!usual) continue; // a chat has no colours or sizes
    m.colour ||= hex(style.color || (tag === 'FONT' && el.color));
    m.background ||= hex(style.backgroundColor);
    m.size ||= tag === 'FONT' && el.size ? FONT_SIZES[el.size] || 0 : /px$/.test(style.fontSize) ? Math.round(parseFloat(style.fontSize)) : 0;
  }
  if (m.colour === usual?.colour) m.colour = '';
  if (m.size === usual?.size) m.size = 0;
  return m;
}

/** inline is the content of one paragraph, line by line. Without usual it is a chat's. */
function inline(nodes, usual) {
  const lines = [[]];
  const add = (text, node) => {
    const marks = marksOf(node, usual);
    const line = lines.at(-1);
    const id = JSON.stringify(marks);
    if (line.at(-1)?.id === id) line.at(-1).text += text; else line.push({ text, marks, id });
  };
  const walk = (node) => {
    if (node.nodeType === 3) {
      const text = (usual ? words : typed)(node.data);
      if (text) add(escape(text), node);
    } else if (node.nodeType !== 1) return;
    else if (node.nodeName === 'BR') lines.push([]);
    else if (node.nodeName === 'IMG') {
      const alt = node.alt.replace(/[[\]|\\\n]/g, ' ').trim();
      const width = Number(node.getAttribute('width')) || 0;
      if (node.dataset.ref) add(`![${alt}${width ? `|${width}` : ''}](${node.dataset.ref})`, node);
    } else if (node.dataset.src) add(node.dataset.src, node);
    else node.childNodes.forEach(walk);
  };
  nodes.forEach(walk);
  return lines.map((runs) => runs.reduce((out, run) => out + format(run, out), ''))
    .map((line) => (usual ? line.replace(/ {2,}/g, ' ').trim() : line));
}

/** format writes one run of words that look the same; before is what stands in front. */
function format({ text, marks: m }, before) {
  const [, lead, core, tail] = /^(\s*)(.*?)(\s*)$/s.exec(text);
  if (!core) return text;
  let out = core;
  if (m.href) {
    const url = m.href.replace(/[\s()]/g, encodeURIComponent).replace(/\(/g, '%28').replace(/\)/g, '%29');
    out = core.replace(/\\/g, '') === m.href ? core : `[${core}](${url})`;
  }
  const options = [m.bold && 'bold', m.italic && 'italic', m.underline && 'underline', m.strike && 'strike', m.code && !m.href && 'code',
    m.colour && `colour=${m.colour}`, m.background && `background=${m.background}`, m.size && `size=${m.size}`].filter(Boolean);
  if (options.length === 1 && (m.bold || m.italic) && !(before + lead).endsWith('*')) {
    const star = m.bold ? '**' : '*';
    out = star + out + star;
  } else if (options.length) out = `[${out}]{${options.join(' ')}}`;
  return lead + out + tail;
}
