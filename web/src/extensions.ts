// Extensions are separate services aeman shows as part of itself under
// /x/<name>/ (docs/design/extensions.md). /api/config lists the ones this
// visitor may read; the header draws one link per entry. The server already
// keeps each entry under its extension's prefix — the check is repeated here
// so a link in aeman's own header can never lead off the site.

import type { AppConfig, ExtensionLink } from "./api/client";

const NAME = /^[a-z][a-z0-9-]*$/;

/** extensionLinks is what the header draws: the config's entries in its
 *  order, an untitled one named by its extension, and none that would leave
 *  the extension's own pages. Empty before the config answers and on a server
 *  without extensions. */
export function extensionLinks(
  config: Pick<AppConfig, "extensions"> | null | undefined,
): ExtensionLink[] {
  const out: ExtensionLink[] = [];
  for (const e of config?.extensions ?? []) {
    if (!NAME.test(e.name) || !e.href.startsWith(`/x/${e.name}/`)) continue;
    out.push({ name: e.name, title: e.title.trim() || e.name, href: e.href });
  }
  return out;
}
