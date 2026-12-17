export const origin = 'https://9lives.run';
export const docsOrigin = 'https://docs.9lives.run';

// The overview is built at /docs and served at the documentation site's root.
/** @param {string} path */
export function docsUrl(path) {
  return docsOrigin + (path === '/docs' ? '/' : path);
}
