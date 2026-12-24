// Draw the frames readme.py saved, through xterm.js. NODE_PATH holds @xterm/xterm and playwright;
// CHROME names the browser if Playwright has none of its own.
//
//   node e2e/demo/frames.mjs DIR     # DIR/*.ans and frames.json in, DIR/*.png and *.txt out
import fs from 'node:fs';
import path from 'node:path';
import { createRequire } from 'node:module';

const require = createRequire(path.resolve(process.env.NODE_PATH ?? 'node_modules', 'x.js'));
const { chromium } = require('playwright');
const xtermJs = fs.readFileSync(require.resolve('@xterm/xterm/lib/xterm.js'), 'utf8');
const xtermCss = fs.readFileSync(require.resolve('@xterm/xterm/css/xterm.css'), 'utf8');
const dir = process.argv[2];
const frames = JSON.parse(fs.readFileSync(path.join(dir, 'frames.json'), 'utf8'));

const theme = {
  background: '#1d1f23', foreground: '#d4d7dc', cursor: '#d4d7dc',
  black: '#1d1f23', red: '#e06c75', green: '#98c379', yellow: '#e5c07b', blue: '#61afef', magenta: '#c678dd',
  cyan: '#56b6c2', white: '#d4d7dc', brightBlack: '#7f8794', brightRed: '#e06c75', brightGreen: '#98c379',
  brightYellow: '#e5c07b', brightBlue: '#61afef', brightMagenta: '#c678dd', brightCyan: '#56b6c2', brightWhite: '#ffffff',
};
const html = f => `<!doctype html><html><head><style>${xtermCss}
  body { margin: 0; background: ${theme.background}; }
  .win { display: inline-block; background: ${theme.background}; }
  .caption { font: 600 15px -apple-system, Helvetica, sans-serif; color: #e5c07b; padding: 10px 14px;
             border-bottom: 1px solid #33373e; }
  #term { padding: 10px 14px 12px; }
</style><script>${xtermJs}</script></head><body>
<div class="win"><div class="caption">${f.caption}</div><div id="term"></div></div></body></html>`;

const browser = await chromium.launch({ executablePath: process.env.CHROME });
const page = await (await browser.newContext({ viewport: { width: 900, height: 700 }, deviceScaleFactor: 2 })).newPage();
for (const f of frames) {
  await page.setContent(html(f));
  const data = fs.readFileSync(path.join(dir, f.name + '.ans'), 'utf8');
  const text = await page.evaluate(async ({ f, theme, data }) => {
    const term = new Terminal({ cols: f.cols, rows: f.rows, theme, fontFamily: 'Menlo, monospace', fontSize: 14,
      lineHeight: 1.15, cursorBlink: false, cursorInactiveStyle: 'none', customGlyphs: true, scrollback: 5000 });
    term.open(document.getElementById('term'));
    await new Promise(r => term.write(data, r));
    await document.fonts.ready;
    const b = term.buffer.active, lines = [];
    for (let y = 0; y < f.rows; y++) lines.push(b.getLine(b.viewportY + y).translateToString(true));
    return lines.join('\n').replace(/\n+$/, '\n');
  }, { f, theme, data });
  await page.waitForTimeout(150);
  await page.locator('.win').screenshot({ path: path.join(dir, f.name + '.png') });
  fs.writeFileSync(path.join(dir, f.name + '.txt'), text);
}
await browser.close();
console.log(frames.length, 'frames drawn');
