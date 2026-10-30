import {
  cleanup,
  fireEvent,
  render,
  screen,
  within,
} from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ShareFiles } from "./ShareFiles";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

const files = [
  { id: "first", name: "first.png", contentType: "image/png", sizeBytes: 100 },
  {
    id: "second",
    name: "second.jpg",
    contentType: "image/jpeg",
    sizeBytes: 200,
  },
  { id: "third", name: "notes.txt", contentType: "text/plain", sizeBytes: 20 },
];
const fileURL = (id: string) => `/files/${id}`;

describe("ShareFiles", () => {
  it("automatically shows the first image above the share link", () => {
    render(
      <ShareFiles files={files} fileURL={fileURL}>
        <input
          aria-label="Public link"
          readOnly
          value="https://example.com/s/token"
        />
      </ShareFiles>,
    );
    const gallery = screen.getByRole("region", { name: "File preview" });
    expect(
      within(gallery).getByRole("img", { name: "first.png" }),
    ).toHaveAttribute("src", "/files/first?preview=1");
    expect(
      gallery.compareDocumentPosition(
        screen.getByRole("textbox", { name: "Public link" }),
      ) & Node.DOCUMENT_POSITION_FOLLOWING,
    ).toBeTruthy();
    expect(
      within(gallery).getByRole("button", { name: "Previous file" }),
    ).toBeDisabled();
    expect(within(gallery).getByText("File 1 of 3")).toBeInTheDocument();
  });

  it("browses forward and back and leaves unsupported files downloadable", () => {
    render(<ShareFiles files={files} fileURL={fileURL} />);
    const gallery = screen.getByRole("region", { name: "File preview" });
    fireEvent.click(within(gallery).getByRole("button", { name: "Next file" }));
    expect(
      within(gallery).getByRole("img", { name: "second.jpg" }),
    ).toHaveAttribute("src", "/files/second?preview=1");
    expect(
      within(gallery).queryByRole("img", { name: "first.png" }),
    ).not.toBeInTheDocument();
    fireEvent.click(within(gallery).getByRole("button", { name: "Next file" }));
    expect(
      within(gallery).getByText(/Preview unavailable/),
    ).toBeInTheDocument();
    expect(
      within(gallery).getByRole("link", { name: "Download notes.txt" }),
    ).toHaveAttribute("href", "/files/third");
    expect(
      within(gallery).getByRole("button", { name: "Next file" }),
    ).toBeDisabled();
    fireEvent.click(
      within(gallery).getByRole("button", { name: "Previous file" }),
    );
    expect(
      within(gallery).getByRole("img", { name: "second.jpg" }),
    ).toBeInTheDocument();
  });

  it("selects the top gallery from a file-list action and moves keyboard focus there", () => {
    const scrolling = vi.spyOn(HTMLElement.prototype, "scrollIntoView");
    render(<ShareFiles files={files} fileURL={fileURL} />);
    fireEvent.click(screen.getByRole("button", { name: "Preview second.jpg" }));
    const gallery = screen.getByRole("region", { name: "File preview" });
    expect(gallery).toHaveFocus();
    expect(
      within(gallery).getByRole("img", { name: "second.jpg" }),
    ).toBeInTheDocument();
    expect(screen.getAllByRole("img")).toHaveLength(1);
    expect(scrolling).toHaveBeenCalledWith({ block: "start" });
  });

  it("recovers from an image error when moving to another file", () => {
    render(<ShareFiles files={files} fileURL={fileURL} />);
    const gallery = screen.getByRole("region", { name: "File preview" });
    fireEvent.error(within(gallery).getByRole("img"));
    expect(within(gallery).getByRole("alert")).toBeInTheDocument();
    fireEvent.click(
      within(gallery).getByRole("button", { name: "Retry preview" }),
    );
    fireEvent.load(within(gallery).getByRole("img"));
    expect(within(gallery).queryByRole("alert")).not.toBeInTheDocument();
    fireEvent.click(within(gallery).getByRole("button", { name: "Next file" }));
    fireEvent.load(within(gallery).getByRole("img"));
    expect(within(gallery).queryByRole("alert")).not.toBeInTheDocument();
    expect(within(gallery).queryByRole("status")).not.toBeInTheDocument();
  });

  it("does not load media or show navigation for pending or deleting shares", () => {
    render(
      <ShareFiles files={files} completedFiles={0}>
        <p>Upload in progress</p>
      </ShareFiles>,
    );
    expect(
      screen.queryByRole("region", { name: "File preview" }),
    ).not.toBeInTheDocument();
    expect(screen.queryByRole("img")).not.toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.getByText("0/3 uploaded")).toBeInTheDocument();
  });

  it("handles an empty share without an empty gallery", () => {
    render(<ShareFiles files={[]} fileURL={fileURL} />);
    expect(
      screen.queryByRole("region", { name: "File preview" }),
    ).not.toBeInTheDocument();
  });
});
