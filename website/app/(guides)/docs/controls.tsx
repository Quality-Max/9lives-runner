'use client';

import { useEffect, useRef, useState } from 'react';
import { Menu, Search as Lens, X } from 'lucide-react';
import { search, type Entry } from './search';

export function MenuToggle() {
  const menu = useRef<HTMLDetailsElement>(null);
  useEffect(() => {
    const node = menu.current!;
    const panel = document.getElementById('docs-menu')!;
    function close(e: KeyboardEvent) {
      if (e.key === 'Escape' && node.open) {
        node.open = false;
        node.querySelector('summary')?.focus();
      }
    }
    function outside(e: PointerEvent) {
      if (e.target instanceof Node && !node.contains(e.target) && !panel.contains(e.target)) node.open = false;
    }
    const selected = panel.querySelector<HTMLElement>('[aria-current="page"]');
    if (selected && selected.offsetTop > panel.clientHeight - 60) panel.scrollTop = selected.offsetTop - 100;
    window.addEventListener('keydown', close);
    window.addEventListener('pointerdown', outside);
    return () => {
      window.removeEventListener('keydown', close);
      window.removeEventListener('pointerdown', outside);
    };
  }, []);
  return <details ref={menu} className="docs-menu-button">
    <summary aria-controls="docs-menu" aria-label="Documentation menu"><Menu/><X/></summary>
  </details>;
}

function Excerpt({ item, query }: { item: Entry; query: string }) {
  if (!query) return null;
  const at = item.text.toLowerCase().indexOf(query.toLowerCase());
  if (at === -1) return null;
  const start = Math.max(0, at - 45), end = at + query.length;
  return <span className="docs-excerpt">
    {start > 0 && '…'}{item.text.slice(start, at)}<mark>{item.text.slice(at, end)}</mark>
    {item.text.slice(end, end + 74)}{item.text.length > end + 74 && '…'}
  </span>;
}

export function Search() {
  const dialog = useRef<HTMLDialogElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const [index, setIndex] = useState<Entry[]>();
  const list = useRef<HTMLDivElement>(null);
  const [failed, setFailed] = useState(false);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const hits = search(index ?? [], query);
  useEffect(() => {
    const node = dialog.current!;
    function shortcut(e: KeyboardEvent) {
      if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        if (!node.open) node.showModal();
        input.current?.select();
      }
    }
    window.addEventListener('keydown', shortcut);
    return () => window.removeEventListener('keydown', shortcut);
  }, []);
  async function load() {
    if (index) return;
    setFailed(false);
    try {
      const response = await fetch('/docs-search.json');
      if (!response.ok) throw new Error();
      setIndex(await response.json());
    } catch { setFailed(true); }
  }
  function move(delta: number) {
    if (!hits.length) return;
    const i = (active + delta + hits.length) % hits.length;
    setActive(i);
    document.getElementById('hit-' + i)?.scrollIntoView({ block: 'nearest' });
  }
  return <>
    <button className="docs-search" type="button" aria-label="Search documentation" onClick={() => dialog.current?.showModal()}>
      <Lens size={17}/><span>Search documentation…</span><kbd>⌘ K</kbd>
    </button>
    <dialog ref={dialog} className="docs-dialog" aria-label="Search documentation"
      onClick={e => { if (e.target === e.currentTarget) dialog.current?.close(); }}>
      <div>
        <div className="docs-query"><Lens size={20} />
          <input ref={input} type="text" role="searchbox" autoComplete="off" aria-label="Search guides" placeholder="Search guides and commands"
            onFocus={load} value={query} onChange={e => { setQuery(e.target.value); setActive(0); list.current?.scrollTo(0, 0); }}
            onKeyDown={e => {
              if (e.key === 'Escape') { e.preventDefault(); dialog.current?.close(); }
              if (e.key === 'ArrowDown' || e.key === 'ArrowUp') { e.preventDefault(); move(e.key === 'ArrowDown' ? 1 : -1); }
              if (e.key === 'Enter' && hits[active]) document.getElementById('hit-' + active)?.click();
            }}/>
          <button type="button" aria-label="Close search" onClick={() => dialog.current?.close()}><X size={21}/></button>
        </div>
        <div className="docs-hits" ref={list}>
          <p role="status">{failed ? 'Could not load the index. Close and reopen to retry.' : !index ? 'Loading guides…' :
            !query.trim() ? 'Start here' : hits.length ? 'Matching sections' : 'No matches. Try “XCTest” or “receipt”.'}</p>
          {hits.map((item, i) => <a id={'hit-' + i} href={item.path} key={item.path} data-active={active === i}
            onClick={() => dialog.current?.close()} onFocus={() => setActive(i)}>
            <small>{item.title}</small>{item.heading}
            <Excerpt item={item} query={query.trim()}/>
          </a>)}
        </div>
      </div>
    </dialog>
  </>;
}

export function Contents({ sections }: { sections: {id: string; heading: string}[] }) {
  const [active, setActive] = useState('overview');
  useEffect(() => {
    const elements = sections.map(section => document.getElementById(section.id));
    const update = () => {
      let id = 'overview';
      for (const element of elements) if (element && element.getBoundingClientRect().top <= 130) id = element.id;
      setActive(id);
    };
    update();
    window.addEventListener('scroll', update, { passive: true });
    return () => window.removeEventListener('scroll', update);
  }, [sections]);
  return <nav aria-label="On this page">{[{id: 'overview', heading: 'Overview'}, ...sections].map(({id, heading}) =>
    <a href={'#' + id} key={id} aria-current={active === id ? 'location' : undefined}>{heading}</a>)}</nav>;
}

export function CodeControls() {
  useEffect(() => {
    const timers = new Map<HTMLButtonElement, number>();
    async function copy(event: MouseEvent) {
      const button = event.target;
      if (!(button instanceof HTMLButtonElement) || !button.hasAttribute('data-copy-code')) return;
      const code = button.closest('figure')?.querySelector('code')?.textContent;
      if (!code) return;
      try {
        await navigator.clipboard.writeText(code.trimEnd());
        button.textContent = 'Copied';
      } catch { button.textContent = 'Copy failed'; }
      window.clearTimeout(timers.get(button));
      timers.set(button, window.setTimeout(() => { button.textContent = 'Copy'; }, 1800));
    }
    document.addEventListener('click', copy);
    return () => {
      document.removeEventListener('click', copy);
      timers.forEach(id => window.clearTimeout(id));
    };
  }, []);
  return null;
}
