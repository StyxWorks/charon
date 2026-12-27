/** True when `pathname` is `path` itself or a page below it, so a sub-page keeps its section highlighted. */
export const isPathActive = (pathname: string, path: string): boolean =>
  pathname === path || pathname.startsWith(`${path}/`)
