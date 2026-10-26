import {
  cleanup,
  fireEvent,
  render,
  screen,
  waitFor,
} from "@testing-library/react";
import { afterEach, expect, it, vi } from "vitest";
import PdfPreview from "./PdfPreview";

const mocks = vi.hoisted(() => ({ getDocument: vi.fn() }));
vi.mock("pdfjs-dist", () => ({
  getDocument: mocks.getDocument,
  GlobalWorkerOptions: {},
}));
afterEach(() => {
  cleanup();
  vi.clearAllMocks();
});

it("renders bounded PDF pages, navigates, and destroys the document on close", async () => {
  const cancel = vi.fn();
  const getPage = vi.fn().mockResolvedValue({
    getViewport: ({ scale }: { scale: number }) => ({
      width: 612 * scale,
      height: 792 * scale,
    }),
    render: vi.fn().mockReturnValue({ promise: Promise.resolve(), cancel }),
  });
  const destroy = vi.fn().mockResolvedValue(undefined);
  mocks.getDocument.mockReturnValue({
    promise: Promise.resolve({ numPages: 2, getPage }),
    destroy,
  });
  const { unmount } = render(
    <PdfPreview url="/pdf?preview=1" name="document.pdf" />,
  );
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Next page" })).toBeEnabled(),
  );
  expect(mocks.getDocument).toHaveBeenCalledWith(
    expect.objectContaining({
      url: "/pdf?preview=1",
      enableXfa: false,
    }),
  );
  expect(screen.getByRole("button", { name: "Previous page" })).toBeDisabled();
  fireEvent.click(screen.getByRole("button", { name: "Next page" }));
  await waitFor(() =>
    expect(screen.getByRole("button", { name: "Previous page" })).toBeEnabled(),
  );
  expect(getPage).toHaveBeenLastCalledWith(2);
  expect(screen.getByText("Page 2 of 2")).toBeInTheDocument();
  expect(screen.getByRole("button", { name: "Next page" })).toBeDisabled();
  unmount();
  expect(cancel).toHaveBeenCalled();
  expect(destroy).toHaveBeenCalledOnce();
});

it("handles corrupt or unavailable PDFs with a download fallback", async () => {
  mocks.getDocument.mockReturnValue({
    promise: Promise.reject(new Error("invalid PDF")),
    destroy: vi.fn().mockResolvedValue(undefined),
  });
  render(<PdfPreview url="/invalid" name="invalid.pdf" />);
  expect(await screen.findByRole("alert")).toHaveTextContent(
    "Download it to open it",
  );
});
