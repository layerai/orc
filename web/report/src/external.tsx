import type { ComponentChildren } from "preact";
import { safeURL } from "./format";

// External links to a service's page for something orc made or published.
// Only https URLs become links, and they open in a new tab without telling
// the service where the reader came from.
export function External({ url, children }: { url?: string; children: ComponentChildren }) {
  const href = safeURL(url);
  if (!href) return <>{children}</>;
  return (
    <a class="link" href={href} target="_blank" rel="noopener noreferrer">
      {children}
    </a>
  );
}
