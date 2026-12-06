// @vitest-environment jsdom
// Hidden ablation probe. Not part of the repository under test.
import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { ReaderPageList } from "./ReaderToolbarPanels";

describe("eval probe: full reader page list", () => {
  it("renders every page in one list and marks the current page", () => {
    const { container, queryByText } = render(
      <ReaderPageList
        id={1}
        token="tok"
        total={500}
        currentPage={399}
        onGoToPage={() => {}}
      />,
    );
    const items = container.querySelectorAll(".reader-page-list-item");
    expect(items).toHaveLength(500);
    expect(items[0]?.getAttribute("aria-label")).toBe("第 1 页");
    expect(items[499]?.getAttribute("aria-label")).toBe("第 500 页");
    expect(items[399]?.getAttribute("aria-current")).toBe("page");
    expect(queryByText("上一页")).toBeNull();
    expect(queryByText("下一页")).toBeNull();
  });
});
