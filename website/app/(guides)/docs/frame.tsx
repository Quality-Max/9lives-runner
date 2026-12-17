import Image from 'next/image';
import { ArrowLeft, ArrowRight, ArrowUpRight, BookOpen, Bot, ChevronRight, CodeXml, Globe, List, Smartphone } from 'lucide-react';
import { docs, version } from '../../../.docs/content.json';
import { docsHome, docsUrl, JsonLd, origin, project, publisher, repository } from '../../discovery';
import { ThemeToggle } from '../../theme-toggle';
import { Contents, MenuToggle, Search } from './controls';
import './docs.css';

const intro = { label: 'Overview', path: '/docs', group: 'Start here', description: 'Explore 9lives documentation, from your first Playwright test to native Android and iOS drivers, coding agents and validated execution receipts.' };
const entries = [intro, ...docs];
const icons = { 'Start here': BookOpen, 'Native testing': Smartphone, 'Web & execution': Globe, 'Coding agents': Bot, Reference: CodeXml };

export function docMeta(path: string, title: string) {
  const description = entries.find(d => d.path === path)!.description;
  return {
    title, description, alternates: { canonical: docsUrl(path) },
    openGraph: { type: 'website', title, description, url: docsUrl(path), siteName: '9lives', images: ['/og.png'] },
    twitter: { card: 'summary_large_image', title, description, images: ['/og.png'] },
  };
}

type Props = {
  path: string;
  title: string;
  slug?: string;
  sections: { id: string; heading: string }[];
  children: React.ReactNode;
};

export function Frame({ path, title, slug, sections, children }: Props) {
  const index = entries.findIndex(entry => entry.path === path);
  const current = entries[index];
  const prev = entries[index - 1], next = entries[index + 1];
  return <div className="docs" id="overview">
    <JsonLd data={{ '@type': 'TechArticle', name: title, description: current.description,
      url: docsUrl(path), publisher, about: project }} />
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="docs-header">
      <div className="docs-bar">
        <MenuToggle />
        <div className="docs-brand">
          <a href={origin} aria-label="9lives home"><Image unoptimized src="/qualitymax-pendant.svg" alt="" width={34} height={34} />9<span>lives</span></a>
          <a href={docsHome}>Docs</a>
        </div>
        <Search />
        <nav aria-label="Resources">
          <a href={origin + '/research'}>Research</a>
          <a href={repository}>GitHub <ArrowUpRight size={15} /></a>
          <ThemeToggle />
        </nav>
      </div>
    </header>
    <div className="docs-layout">
      <nav className="docs-nav" aria-label="Documentation" id="docs-menu">
        {Object.entries(icons).map(([group, Icon]) =>
          <details open key={group}>
            <summary><Icon size={17} />{group}<ChevronRight size={15} /></summary>
            {entries.filter(doc => doc.group === group).map(doc =>
              <a key={doc.path} href={doc === intro ? docsHome : doc.path} aria-current={path === doc.path ? 'page' : undefined}>{doc.label}</a>)}
          </details>)}
        <a className="docs-release" href={repository + '/releases'}>Releases · v{version} <ArrowUpRight size={14} /></a>
      </nav>
      <main className="docs-main" id="main">
        <div className="docs-crumb"><a href={docsHome}>Docs</a><ChevronRight size={14}/>{current.group}
          <a className="docs-version" href={repository + '/releases/tag/v' + version}>v{version}</a></div>
        <article>
          <h1 id="page-title">{title}</h1>
          {children}
        </article>
        <nav className="docs-pages" aria-label="Adjacent guides">
          {prev && <a href={prev === intro ? docsHome : prev.path}><ArrowLeft size={17} /><span><small>Previous</small>{prev.label}</span></a>}
          {next && <a href={next.path}><span><small>Next</small>{next.label}</span><ArrowRight size={17} /></a>}
        </nav>
        <div className="docs-foot">
          <a href="https://qualitymax.io">9lives by QualityMax</a><a href="https://qualitymax.io/legal">Imprint</a>
          <a href="https://qualitymax.io/privacy">Privacy</a><button type="button" data-qm-cookie-settings hidden>Cookie settings</button>
        </div>
      </main>
      <aside className="docs-aside">
        <strong><List size={16}/> On this page</strong>
        <Contents sections={sections} />
        <div className="docs-support">
          <a href={'/docs-source/' + (slug ?? 'index') + '.txt'}>View Markdown <ArrowUpRight size={14}/></a>
          <a href={repository + '/issues'}>Give feedback <ArrowUpRight size={14}/></a>
          <a href={origin + '/transfer-demo'}>Interactive demo <ArrowUpRight size={14}/></a>
        </div>
      </aside>
    </div>
  </div>;
}
