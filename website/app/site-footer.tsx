import { Brand } from './brand';
import { docsHome, docsUrl } from './discovery';

export function SiteFooter() {
  return <footer className="wrap"><div className="footer-top"><Brand /><p>9lives · Open-source testing framework<br /><span>Built by QualityMax. Apache-2.0.</span></p><a href="https://github.com/Quality-Max/9lives-runner/issues">Questions &amp; feedback ↗</a></div><nav aria-label="9lives guides">
    <a href={docsHome}>Documentation</a>
    <a href={docsUrl('/docs/quickstart')}>First Playwright run</a>
    <a href="/examples">Examples and integrations</a>
    <a href="/playwright-mobile-testing">Mobile testing</a>
    <a href="/playwright-android">Android</a>
    <a href="/playwright-ios">iOS Simulator</a>
    <a href={docsUrl('/docs/mcp')}>MCP server</a>
    <a href="/compare/appium">9lives vs Appium</a>
    <a href="/compare/maestro">9lives vs Maestro</a>
    <a href="/press">Press kit</a>
  </nav><nav aria-label="Legal information"><a href="https://qualitymax.io/legal">Imprint / Impressum</a><a href="https://qualitymax.io/privacy">Privacy / Datenschutz</a><a href="https://qualitymax.io/terms">Terms / Nutzungsbedingungen</a><button type="button" data-qm-cookie-settings hidden>Cookie Settings</button></nav><details><summary>QualityMax service contract information</summary><p><a href="https://qualitymax.io/legal/widerruf">Withdrawal / Widerruf</a> · <a href="https://qualitymax.io/cancel-contract">Cancel contract / Vertrag kündigen</a></p></details><p className="small-note">© 2026 QualityMax · Legal information is maintained on qualitymax.io.</p></footer>;
}
