import type { Metadata } from 'next';
import Script from 'next/script';
import { christmasBootstrap, themeBootstrap } from './theme-bootstrap';
import './globals.css';
const title = '9lives | Playwright E2E testing for coding agents';
const description = 'Playwright E2E testing for coding agents. Run one TypeScript test on web, Android and iOS via CLI or MCP. Mobile is experimental.';

export const metadata: Metadata = {
  metadataBase: new URL('https://9lives.run'),
  title,
  description,
  alternates: { canonical: '/' },
  openGraph: {
    title,
    description,
    url: 'https://9lives.run',
    siteName: '9lives',
    type: 'website',
    images: [{ url: '/og.png', width: 1200, height: 630, alt: 'One TypeScript test for web, Android and iOS. Get results through the CLI or MCP. Mobile is experimental.' }],
  },
  twitter: {
    card: 'summary_large_image',
    title,
    description,
    images: ['/og.png'],
  },
  icons: {
    icon: [
      { url: '/favicon.ico', sizes: '16x16 32x32 48x48' },
      { url: '/qualitymax-pendant.svg', type: 'image/svg+xml', sizes: 'any' },
    ],
    apple: { url: '/apple-touch-icon.png', sizes: '180x180' },
  },
};

export default function RootLayout({ children }: Readonly<{ children: React.ReactNode }>) {
  return (
    <html lang="en" suppressHydrationWarning>
      <head><script dangerouslySetInnerHTML={{ __html: christmasBootstrap + themeBootstrap }} /></head>
      <body>
        {children}
        <Script src="/qualitymax-analytics.js" strategy="afterInteractive" />
      </body>
    </html>
  );
}
