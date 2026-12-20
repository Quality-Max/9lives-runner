/* eslint-disable @next/next/no-html-link-for-pages -- Root navigation must request HTML to avoid the installer redirect. */
import type { Metadata } from 'next';
import { CopyButton } from '../copy-button';
import { docsHome, docsUrl, JsonLd, origin, project, publisher, repository } from '../discovery';
import { Brand } from '../brand';
import { ThemeToggle } from '../theme-toggle';
import { SiteFooter } from '../site-footer';
import './guide.css';

export const source = repository + '/blob/main/';
export const demo = source + 'demo/transfer/README.md';

type Topic = { path: string, title: string, description: string, heading: string };

export function metadataFor({ path, title, description }: Topic): Metadata {
  return {
    title, description, alternates: { canonical: path },
    openGraph: { type: 'website', title, description, url: path, siteName: '9lives', images: ['/og.png'] },
    twitter: { card: 'summary_large_image', title, description, images: ['/og.png'] },
  };
}

export function Sample({ label, children }: { label: string, children: string }) {
  return <div className="command-card">
    <div><span>{label}</span><CopyButton value={children} /></div>
    <pre><code>{children}</code></pre>
  </div>;
}

export function Guide({ topic, children }: { topic: Topic, children: React.ReactNode }) {
  const links = [
    [docsUrl('/docs/quickstart'), 'Run a web test'], ['/playwright-mobile-testing', 'Share a test across platforms'],
    ['/playwright-android', 'Android emulator'], ['/playwright-ios', 'iOS Simulator'],
    ['/examples', 'Examples and integrations'],
    [docsUrl('/docs/mcp'), 'Coding agents and MCP'], ['/compare/appium', 'Compare Appium'],
    ['/compare/maestro', 'Compare Maestro'], ['/press', 'Press kit'],
  ];
  return <>
    <JsonLd data={{ '@type': 'WebPage', name: topic.heading, description: topic.description,
      url: origin + topic.path, publisher, about: project }} />
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="/" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Primary navigation">
        <a href={docsHome}>Docs</a><a href="/#framework">Framework</a><a href="/mosaicast">Demo</a>
        <a href="/research">Research</a><a href={repository}>GitHub ↗</a>
      </nav>
      <ThemeToggle />
    </header>
    <main id="main" className="wrap guide">
      <article>
        <p className="eyebrow">9lives by QualityMax · {topic.path === '/press' ? 'Media' : 'Developer guide'}</p>
        <h1>{topic.heading}</h1>
        {children}
      </article>
      <nav aria-label="Browse guides">{links.map(([href, label]) =>
        <a href={href} key={href} aria-current={href === topic.path ? 'page' : undefined}>{label}</a>)}</nav>
    </main>
    <SiteFooter />
  </>;
}
