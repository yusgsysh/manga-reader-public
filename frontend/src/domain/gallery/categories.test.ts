import { describe, expect, it } from "vitest";
import {
  ALL_CATEGORY_VALUES,
  CATEGORY_META,
  categoryLabel,
  categoryPillStyle,
  normalizeIncludedCategories,
  readableInkOn,
  toggleIncludedCategory,
} from "./categories";

function luminance(hex: string): number {
  const n = Number.parseInt(hex.replace("#", ""), 16);
  const channel = (c: number) => {
    const s = c / 255;
    return s <= 0.03928 ? s / 12.92 : ((s + 0.055) / 1.055) ** 2.4;
  };
  return (
    0.2126 * channel((n >> 16) & 255) +
    0.7152 * channel((n >> 8) & 255) +
    0.0722 * channel(n & 255)
  );
}

function contrast(foreground: string, background: string): number {
  const a = luminance(foreground);
  const b = luminance(background);
  const light = Math.max(a, b);
  const dark = Math.min(a, b);
  return (light + 0.05) / (dark + 0.05);
}

describe("category metadata", () => {
  it("maps every backend category value to a source color", () => {
    for (const value of ALL_CATEGORY_VALUES) {
      const meta = CATEGORY_META[value];
      expect(meta.label).toBeTruthy();
      expect(meta.from).toMatch(/^#[0-9a-f]{6}$/i);
      expect(meta.to).toMatch(/^#[0-9a-f]{6}$/i);
      expect(meta.border).toMatch(/^#[0-9a-f]{6}$/i);
    }
  });

  it("uses the source category colors as a solid fill", () => {
    expect(categoryPillStyle("doujinshi").backgroundColor).toBe("#fc4e4e");
    expect(categoryPillStyle("manga").backgroundColor).toBe("#e78c1a");
    expect(categoryPillStyle("image-set").backgroundColor).toBe("#2756aa");
    expect(categoryPillStyle("asianporn").backgroundColor).toBe("#b452a5");
  });

  it("chooses a readable ink for every category fill", () => {
    for (const value of ALL_CATEGORY_VALUES) {
      const meta = CATEGORY_META[value];
      const ink = readableInkOn(meta.from);
      expect(contrast(ink, meta.from)).toBeGreaterThanOrEqual(4.5);
    }
    expect(categoryPillStyle("doujinshi").color).toBe("#000000");
    expect(categoryPillStyle("image-set").color).toBe("#ffffff");
  });

  it("resolves labels and falls back to Other", () => {
    expect(categoryLabel("artistcg")).toBe("Artist CG");
    expect(categoryLabel("non-h")).toBe("Non-H");
    expect(categoryLabel("image-set")).toBe("Image Set");
    expect(categoryLabel("unknown-cat")).toBe("Other");
    expect(categoryLabel(undefined)).toBe("Other");
  });

  it("normalizes included categories to source order, defaulting to all", () => {
    expect(normalizeIncludedCategories(undefined)).toEqual(ALL_CATEGORY_VALUES);
    expect(normalizeIncludedCategories([])).toEqual(ALL_CATEGORY_VALUES);
    expect(normalizeIncludedCategories(["misc", "doujinshi"])).toEqual([
      "doujinshi",
      "misc",
    ]);
  });

  it("toggles inclusion and never removes the last category", () => {
    expect(toggleIncludedCategory([...ALL_CATEGORY_VALUES], "doujinshi")).toEqual(
      ALL_CATEGORY_VALUES.filter((value) => value !== "doujinshi"),
    );
    expect(toggleIncludedCategory(["misc"], "doujinshi")).toEqual([
      "doujinshi",
      "misc",
    ]);
    expect(toggleIncludedCategory(["misc"], "misc")).toEqual(["misc"]);
  });

  it("lists all source categories in source order", () => {
    expect(ALL_CATEGORY_VALUES).toEqual([
      "doujinshi",
      "manga",
      "artistcg",
      "gamecg",
      "western",
      "non-h",
      "image-set",
      "cosplay",
      "asianporn",
      "misc",
    ]);
  });
});
