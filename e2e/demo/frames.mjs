// Draw the frames readme.py saved, through xterm.js. NODE_PATH holds @xterm/xterm and playwright;
// CHROME names the browser if Playwright has none of its own.
//
//   node e2e/demo/frames.mjs DIR     # DIR/session.ans and frames.json in, DIR/NNN.png out, and the text of
//                                    # each finished step in DIR/NAME.txt
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

const require = createRequire(path.resolve(process.env.NODE_PATH ?? 'node_modules', 'x.js'));
const { chromium } = require('playwright');
const xtermJs = fs.readFileSync(require.resolve('@xterm/xterm/lib/xterm.js'), 'utf8');
const xtermCss = fs.readFileSync(require.resolve('@xterm/xterm/css/xterm.css'), 'utf8');
const dir = process.argv[2];
const { cols, rows, frames } = JSON.parse(fs.readFileSync(path.join(dir, 'frames.json'), 'utf8'));
const session = fs.readFileSync(path.join(dir, 'session.ans'));

const theme = {
  background: '#1d1f23', foreground: '#e8ebf0', cursor: '#d4d7dc',
  black: '#1d1f23', red: '#e06c75', green: '#98c379', yellow: '#e5c07b', blue: '#61afef', magenta: '#c678dd',
  cyan: '#56b6c2', white: '#d4d7dc', brightBlack: '#8b939f', brightRed: '#e06c75', brightGreen: '#98c379',
  brightYellow: '#e5c07b', brightBlue: '#61afef', brightMagenta: '#c678dd', brightCyan: '#56b6c2', brightWhite: '#ffffff',
};
const html = `<!doctype html><html><head><style>${xtermCss}
  body { margin: 0; background: ${theme.background}; }
  .win { display: inline-block; background: ${theme.background}; }
  .caption { font: 600 17px -apple-system, Helvetica, sans-serif; color: #e5c07b; padding: 10px 10px;
             border-bottom: 1px solid #33373e; }
  #term { padding: 10px 10px 8px; }
</style><script>${xtermJs}</script></head><body>
<div class="win"><div class="caption"></div><div id="term"></div></div></body></html>`;

const browser = await chromium.launch({ executablePath: process.env.CHROME });
const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, deviceScaleFactor: 2 })).newPage();
await page.setContent(html);
await page.evaluate(async ({ cols, rows, theme }) => {
  window.term = new Terminal({ cols, rows, theme, fontFamily: 'Menlo, monospace', fontSize: 14,
    lineHeight: 1.2, cursorBlink: false, cursorInactiveStyle: 'block', customGlyphs: true });
  term.open(document.getElementById('term'));
  await document.fonts.ready;
}, { cols, rows, theme });
let start = 0, size;
for (const [i, f] of frames.entries()) {
  const text = await page.evaluate(async ({ caption, data }) => {
    document.querySelector('.caption').textContent = caption;
    await new Promise(r => term.write(Uint8Array.from(atob(data), c => c.charCodeAt(0)), r));
    await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
    const b = term.buffer.active, lines = [];
    for (let y = 0; y < term.rows; y++) lines.push(b.getLine(b.viewportY + y).translateToString(true));
    return lines.join('\n').replace(/\n+$/, '\n');
  }, { caption: f.caption, data: session.subarray(start, f.end).toString('base64') });
  start = f.end;
  // A frame of another size makes ffmpeg drop every frame before it.
  const { width } = await page.locator('.win').boundingBox();
  if (width !== (size ??= width)) throw new Error(`the caption is wider than the terminal: ${f.caption}`);
  await page.locator('.win').screenshot({ path: path.join(dir, String(i).padStart(3, '0') + '.png') });
  if (f.name) fs.writeFileSync(path.join(dir, f.name + '.txt'), text);
}
await browser.close();
console.log(frames.length, 'frames drawn');
