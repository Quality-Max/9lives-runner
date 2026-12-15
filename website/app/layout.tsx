import type { Metadata } from 'next';
import Script from 'next/script';
import { themeBootstrap } from './theme-bootstrap';
import './globals.css';
const title = '9lives | TypeScript tests for web, Android and iOS with Playwright';
const description = 'Share a TypeScript test across Chromium, Android and iOS Simulator with @9l/playwright. Experimental native drivers run without Appium. Inspect each JSON receipt.';

export const metadata: Metadata = {
  metadataBase: new URL('https://9lives.run'),
  title,
  description,
  alternates: { canonical: '/' },
  openGraph: {
    title,
    description,
    url: 'https://9lives.run',
    siteName: '9Lives',
    type: 'website',
    images: [{ url: '/og.png', width: 1200, height: 630, alt: '9lives by QualityMax runs one TypeScript test in Chromium and on experimental native Android and iOS targets' }],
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
      <head><script dangerouslySetInnerHTML={{ __html: themeBootstrap }} /></head>
      <body>
        {children}
        <Script src="/qualitymax-analytics.js" strategy="afterInteractive" />
      </body>
    </html>
  );
}
