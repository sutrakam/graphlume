// The /api/v1 discovery document: { name, profile, project, version, links: { call, openapi, tools } }.
/** @returns {{name: string, project: string, profile: string, version: string, openapi: string}|null} */
export function parseServerInfo(doc) {
  if (!doc || typeof doc !== 'object') return null;
  const links = doc.links && typeof doc.links === 'object' ? doc.links : {};
  const own = (u) => (typeof u === 'string' && u.startsWith('/') && !u.startsWith('//') ? u : '');
  return {
    name: String(doc.name || ''), project: String(doc.project || ''), profile: String(doc.profile || ''), version: String(doc.version || ''),
    openapi: own(links.openapi),
  };
}
