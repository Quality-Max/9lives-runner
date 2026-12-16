import type { Metadata } from 'next';
import Script from 'next/script';
import { themeBootstrap } from './theme-bootstrap';
import './globals.css';
const title = '9lives | Playwright testing for web, Android and iOS';
const description = 'Run Playwright tests locally with 9lives by QualityMax. Share TypeScript checks across Chromium, Android emulators and iOS Simulator. Mobile is experimental.';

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
