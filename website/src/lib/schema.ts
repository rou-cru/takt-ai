import { SITE } from "../data/site";

const HOME = "https://takt-ai.roura.xyz/";

// Ties the project to roura.xyz, which describes the same person on its home page.
const author = { "@type": "Person", name: SITE.author, url: SITE.parent };

export const siteSchema = [
  {
    "@type": "WebSite",
    "@id": `${HOME}#website`,
    name: SITE.name,
    alternateName: "Takt",
    url: HOME,
    description: SITE.description,
    inLanguage: "en",
    publisher: author,
  },
  {
    "@type": "SoftwareApplication",
    "@id": `${HOME}#software`,
    name: SITE.name,
    url: HOME,
    description: SITE.description,
    applicationCategory: "DeveloperApplication",
    operatingSystem: "macOS, Linux",
    license: "https://www.gnu.org/licenses/agpl-3.0.html",
    isAccessibleForFree: true,
    offers: { "@type": "Offer", price: "0", priceCurrency: "USD" },
    sameAs: [SITE.repository],
    author,
  },
];

/** Breadcrumb for a page below the home page. */
export function breadcrumb(...trail: readonly { name: string; path: string }[]) {
  return {
    "@type": "BreadcrumbList",
    itemListElement: [{ name: SITE.name, path: "/" }, ...trail].map(({ name, path }, i) => ({
      "@type": "ListItem",
      position: i + 1,
      name,
      item: new URL(path, HOME).href,
    })),
  };
}
