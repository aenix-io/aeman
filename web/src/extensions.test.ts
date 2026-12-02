import { describe, expect, it } from "vitest";
import { extensionLinks } from "./extensions";

describe("extensionLinks", () => {
  it("is empty on a server without extensions and before the config answers", () => {
    expect(extensionLinks(null)).toEqual([]);
    expect(extensionLinks({})).toEqual([]);
    expect(extensionLinks({ extensions: [] })).toEqual([]);
  });

  it("is one link per entry, in the server's order", () => {
    expect(
      extensionLinks({
        extensions: [
          { name: "sales", title: "Sales", href: "/x/sales/" },
          { name: "billing", title: "Billing", href: "/x/billing/today" },
        ],
      }),
    ).toEqual([
      { name: "sales", title: "Sales", href: "/x/sales/" },
      { name: "billing", title: "Billing", href: "/x/billing/today" },
    ]);
  });

  it("names a link by the extension when it has no title", () => {
    expect(
      extensionLinks({ extensions: [{ name: "sales", title: "", href: "/x/sales/" }] }),
    ).toEqual([{ name: "sales", title: "sales", href: "/x/sales/" }]);
  });

  it("leaves out a link that would lead outside the extension's own pages", () => {
    expect(
      extensionLinks({
        extensions: [
          { name: "sales", title: "Sales", href: "https://evil.example/" },
          { name: "sales", title: "Sales", href: "/x/billing/" },
          { name: "sales", title: "Sales", href: "//evil.example/x/sales/" },
          { name: "", title: "Nobody", href: "/x//" },
        ],
      }),
    ).toEqual([]);
  });
});
