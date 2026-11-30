// look: make pictures of an HTML file, so that the agent can see how the page looks (kingo 2.0: internal/tools).
//
//     look page.html              pictures of the whole page, from top to bottom: look/page-1.png, look/page-2.png, ...
//     look page.html --width 600  the same in a window 600 pixels wide (default 1000), for example a phone
//     look page.html --pdf        the page as it prints: look/page.pdf
//
// kingo 1.4 (setup/claude/bin/look) gave Chrome's own command line a page with a frame around the student's, one
// picture per part. Here playwright-core opens the page itself, through setup.js: the same browser, and the same
// locks as clickthrough, so a page that look opens cannot reach the services on this laptop either.
//
// A long page needs several pictures: one of 1000 x 9000 would be shrunk before a model sees it, and the text would be
// unreadable. So look takes one picture per 1200 pixels, at most 8.
'use strict';
const fs = require('fs');
const path = require('path');
const { pathToFileURL } = require('url');

const PART = 1200; // the height of one picture
const MOST = 8;    // no more pictures than this of one page
const WAIT = 4000; // milliseconds for the page's scripts and pictures after it has loaded

const say = (s) => process.stdout.write(s + '\n');
function stop(s) {
  process.stderr.write('look: ' + s + '\n');
  process.exit(1);
}
function usage(code) {
  const text = fs.readFileSync(__filename, 'utf8').split('\n').slice(2, 6).map((l) => l.replace(/^\/\/ ?/, ''));
  process.stdout.write(text.join('\n') + '\n');
  process.exit(code);
}

let file = '';
let pdf = false;
let width = 1000;
const args = process.argv.slice(2);
for (let i = 0; i < args.length; i++) {
  const a = args[i];
  if (a === '-h' || a === '--help') usage(0);
  else if (a === '--pdf') pdf = true;
  else if (a === '--width') width = args[++i];
  else if (a.startsWith('--width=')) width = a.slice(8);
  else if (a.startsWith('-')) stop('unknown option ' + a + ' (look --help)');
  else if (file) stop('one file at a time');
  else file = a;
}
if (!file) usage(2);
if (!/^[0-9]+$/.test(String(width))) stop('--width takes a number of pixels');
width = Number(width);
if (width < 200 || width > 3000) stop('--width must be between 200 and 3000');
if (/^https?:/i.test(file)) stop('look takes a file, not an address. Save the page as a file first.');
if (!fs.existsSync(file) || !fs.statSync(file).isFile()) stop('there is no file ' + file);

const page = fs.realpathSync(file);
const name = path.basename(file).replace(/\.[^.]*$/, '');
const out = path.join(process.cwd(), 'look');
try {
  fs.mkdirSync(out, { recursive: true });
} catch (e) {
  stop('cannot make the folder ' + out);
}

const { chromium } = require('playwright-core');

(async () => {
  const browser = await chromium.launch(); // setup.js: kingo's browser, its locks, and one program if a Mac needs it
  try {
    const tab = await browser.newPage({ viewport: { width, height: PART } });
    await tab.goto(pathToFileURL(page).href, { waitUntil: 'load', timeout: 30000 });
    await tab.waitForLoadState('networkidle', { timeout: WAIT }).catch(() => {});
    if (pdf) {
      const where = path.join(out, name + '.pdf');
      await tab.pdf({ path: where, printBackground: true });
      say('look: ' + file + ' as it prints: look/' + name + '.pdf');
      return;
    }
    let height = await tab.evaluate(() =>
      Math.max(document.documentElement.scrollHeight, document.body ? document.body.scrollHeight : 0));
    if (!(height >= 1)) height = PART;
    let parts = Math.ceil(height / PART);
    let cut = '';
    if (parts > MOST) {
      cut = ' (the page goes on: only the first ' + MOST + ' parts are shown)';
      parts = MOST;
    }
    for (const f of fs.readdirSync(out)) {
      if (new RegExp('^' + name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&') + '-[0-9]+\\.png$').test(f)) fs.rmSync(path.join(out, f));
    }
    for (let k = 0; k < parts; k++) {
      const top = k * PART;
      const h = Math.max(50, Math.min(PART, height - top));
      await tab.screenshot({ path: path.join(out, name + '-' + (k + 1) + '.png'), fullPage: true, clip: { x: 0, y: top, width, height: h } });
    }
    say('look: ' + file + ' is ' + width + ' x ' + height + ' pixels, in ' + parts + ' picture(s) from top to bottom' + cut + ':');
    for (let k = 1; k <= parts; k++) say('  look/' + name + '-' + k + '.png');
    say('Read them with your tool for reading files to see the page.');
  } finally {
    await browser.close();
  }
})().catch((e) => stop(String((e && e.message) || e).split('\n').slice(0, 3).join(' ')));
