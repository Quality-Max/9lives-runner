import { readFileSync, writeFileSync, mkdirSync, existsSync } from 'node:fs';
import { dirname, posix } from 'node:path';
import { fileURLToPath } from 'node:url';
import MarkdownIt from 'markdown-it';
import GithubSlugger from 'github-slugger';
import hljs from 'highlight.js/lib/common';
import { docsUrl, docsOrigin } from '../origins.mjs';
import { sitemapUrls } from './indexnow.mjs';
import { catalog } from './docs-catalog.mjs';

process.chdir(dirname(fileURLToPath(import.meta.url)) + '/..');
const repo = 'https://github.com/Quality-Max/9lives-runner';
const docs = Object.entries(catalog).flatMap(([group, entries]) =>
  entries.map(([slug, label, description, file = 'docs/' + slug + '.md']) =>
    ({ group, label, slug, description, file, path: '/docs/' + slug })));
const sources = new Map(docs.map(doc => [doc.file, doc.path]));
// Vercel can provide only the website directory. Never mix revisions or
// silently use main when the deployment source is unavailable.
const sdk = 'packages/playwright/package.json';
const files = [...sources.keys(), sdk];
const content = new Map();
if (process.env.VERCEL === '1' && !existsSync('../docs')) {
  const sha = process.env.VERCEL_GIT_COMMIT_SHA;
  if (!/^[a-f0-9]{40}$/.test(sha ?? '')) throw Error('A full Git commit SHA is required for a website-only build');
  const base = 'https://raw.githubusercontent.com/Quality-Max/9lives-runner/' + sha + '/';
  for (let i = 0; i < files.length; i += 6) {
    await Promise.all(files.slice(i, i + 6).map(async file => {
      const response = await fetch(base + file, {
        credentials: 'omit', redirect: 'error', signal: AbortSignal.timeout(15000),
      });
      if (!response.ok) throw Error('Cannot read ' + file + ' at ' + sha + ' (HTTP ' + response.status + ')');
      content.set(file, await response.text());
    }));
  }
} else {
  for (const file of files) content.set(file, readFileSync('../' + file, 'utf8'));
}
const pages = {};
const index = [];
const fragments = [];
const md = new MarkdownIt({ html: false, linkify: false });
const escape = md.utils.escapeHtml;
md.renderer.rules.table_open = () => '<div class="doc-table" tabindex="0"><table>';
md.renderer.rules.table_close = () => '</table></div>\n';
md.renderer.rules.fence = (tokens, i) => {
  const { content, info } = tokens[i];
  const lang = info.trim().split(/\s/)[0];
  const code = hljs.getLanguage(lang) ? hljs.highlight(content, { language: lang }).value : escape(content);
  return '<figure class="doc-snippet"><figcaption>' + escape(lang || 'text') +
    '<button type="button" data-copy-code aria-live="polite">Copy</button></figcaption><pre tabindex="0"><code>' + code + '</code></pre></figure>\n';
};

function resolveLink(doc, link) {
  if (/^(?:[a-z]+:|\/)/i.test(link)) return link;
  const [relative, hash] = link.split('#');
  const file = relative ? posix.normalize(posix.join(posix.dirname(doc.file), relative)).replace(/\/$/, '') : doc.file;
  const fragment = hash ? '#' + hash : '';
  if (sources.has(file)) {
    const path = sources.get(file);
    if (hash) fragments.push([doc.file, path, decodeURIComponent(hash)]);
    return (relative ? path : '') + fragment;
  }
  if (file === '.' || file === '') return repo + fragment;
  if (file === 'docs/README.md' && !hash) return docsUrl('/docs');
  const directory = !posix.extname(file);
  return repo + (directory ? '/tree/main/' : '/blob/main/') + file + fragment;
}

for (const doc of docs) {
  const slugger = new GithubSlugger();
  const tokens = md.parse(content.get(doc.file), {});
  if (tokens[0]?.tag !== 'h1') throw Error('Missing title in ' + doc.file);
  const title = tokens[1].content.replaceAll('`', '');
  const sections = [];
  const ids = [slugger.slug(title)];
  let section = { path: doc.path, title: doc.label, heading: title, text: doc.description };
  index.push(section);
  for (const [i, token] of tokens.entries()) {
    if (token.type === 'heading_open' && i !== 0) {
      const heading = tokens[i + 1].children.map(t => t.content).join('');
      const id = slugger.slug(heading);
      token.attrSet('id', id);
      ids.push(id);
      if (token.tag === 'h2') sections.push({ heading, id });
      section = { path: doc.path + '#' + id, title: doc.label, heading, text: '' };
      index.push(section);
    }
    for (const child of token.children ?? []) {
      if (child.type === 'link_open') child.attrSet('href', resolveLink(doc, child.attrGet('href')));
      if (child.type === 'image') throw Error('Review image hosting for ' + doc.file);
    }
    if (token.type === 'inline' || token.type === 'fence') {
      section.text += ' ' + (token.children?.map(t => t.content).join(' ') ?? token.content).replace(/\s+/g, ' ');
    }
  }
  if (pages[doc.path]) throw Error('Duplicate route ' + doc.path);
  pages[doc.path] = { ...doc, title, sections, ids, html: md.renderer.render(tokens.slice(3), md.options, {}) };
}
for (const [source, path, hash] of fragments) {
  if (!pages[path].ids.includes(hash)) throw Error(source + ' links to missing ' + path + '#' + hash);
}
const published = sitemapUrls(readFileSync('public/docs-sitemap.xml', 'utf8'), docsOrigin);
const routes = ['/docs', ...docs.map(doc => doc.path)].map(docsUrl);
if (routes.sort().join() !== published.sort().join()) throw Error('Update the documentation URLs in public/docs-sitemap.xml');
// Serve plain text from this build, including guides that have not reached main yet.
mkdirSync('public/docs-source', { recursive: true });
for (const doc of docs) {
  writeFileSync('public/docs-source/' + doc.slug + '.txt', content.get(doc.file));
}
const directory = docs.map(doc => '- [' + doc.label + '](' + docsUrl(doc.path) + ') — ' + doc.description);
writeFileSync('public/docs-source/index.txt', '# 9lives documentation\n\n' + directory.join('\n') + '\n');
mkdirSync('.docs', { recursive: true });
writeFileSync('.docs/content.json', JSON.stringify({ docs, pages, version: JSON.parse(content.get(sdk)).version }));
writeFileSync('public/docs-search.json', JSON.stringify(index));
console.log('Prepared ' + docs.length + ' guides and ' + index.length + ' searchable sections.');
