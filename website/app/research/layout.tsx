/* eslint-disable @next/next/no-html-link-for-pages -- Full document navigation sends the HTML Accept header required by the root installer negotiation. */
import { Brand } from '../brand';
import { SiteFooter } from '../site-footer';
import { ThemeToggle } from '../theme-toggle';
import './research.css';

export default function ResearchLayout({ children }: { children: React.ReactNode }) {
  return <>
    <a className="skip-link" href="#main">Skip to content</a>
    <header className="site-header wrap">
      <div className="brand-lockup"><Brand /><a className="product-logo" href="/" aria-label="9lives home">9<span>lives</span></a></div>
      <nav aria-label="Primary navigation">
        <a href="/#framework">Framework</a>
        <a href="/#demo">Demo</a>
        <a href="/research" aria-current="location">Research</a>
        <a href="/#start">Get started</a>
        <a href="https://github.com/Quality-Max/9lives-runner">GitHub ↗</a>
      </nav>
      <ThemeToggle />
    </header>
    <main id="main" className="wrap research">{children}</main>
    <SiteFooter />
  </>;
}
