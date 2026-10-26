import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { FileList } from "./FileList";

afterEach(cleanup);

vi.mock("./PdfPreview", () => ({
  default: ({ url, name }: { url: string; name: string }) => (
    <div data-testid="pdf-viewer" data-url={url}>
      {name}
    </div>
  ),
}));

describe("FileList", () => {
  for (const [contentType, name, tag] of [
    ["image/png", "photo.png", "IMG"],
    ["video/mp4", "clip.mp4", "VIDEO"],
    ["audio/mpeg", "song.mp3", "AUDIO"],
  ]) {
    it(`loads ${contentType} only when requested and releases it on close`, () => {
      const { container } = render(
        <FileList
          files={[{ id: "file", name, contentType, sizeBytes: 1024 }]}
          fileURL={(id) => `/files/${id}`}
        />,
      );
      expect(container.querySelector("img, video, audio, iframe")).toBeNull();
      const toggle = screen.getByRole("button", { name: `Preview ${name}` });
      expect(toggle).toHaveAttribute("aria-expanded", "false");
      fireEvent.click(toggle);
      const media = container.querySelector("img, video, audio, iframe");
      expect(media?.tagName).toBe(tag);
      expect(media).toHaveAttribute("src", "/files/file?preview=1");
      expect(screen.getByRole("link", { name })).toHaveAttribute(
        "href",
        "/files/file",
      );
      if (tag === "VIDEO" || tag === "AUDIO") {
        expect(media).toHaveAttribute("controls");
        expect(media).not.toHaveAttribute("autoplay");
      }
      if (tag === "IFRAME") expect(media).toHaveAttribute("sandbox", "");
      fireEvent.click(
        screen.getByRole("button", { name: `Hide preview of ${name}` }),
      );
      expect(container.querySelector("img, video, audio, iframe")).toBeNull();
    });
  }

  it("loads the PDF renderer on demand without embedding raw uploaded documents", async () => {
    render(
      <FileList
        files={[
          {
            id: "pdf",
            name: "document.pdf",
            contentType: "application/pdf",
            sizeBytes: 1024,
          },
        ]}
        fileURL={(id) => `/files/${id}`}
      />,
    );
    expect(screen.queryByTestId("pdf-viewer")).not.toBeInTheDocument();
    fireEvent.click(
      screen.getByRole("button", { name: "Preview document.pdf" }),
    );
    expect(await screen.findByTestId("pdf-viewer")).toHaveAttribute(
      "data-url",
      "/files/pdf?preview=1",
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Hide preview of document.pdf" }),
    );
    expect(screen.queryByTestId("pdf-viewer")).not.toBeInTheDocument();
  });

  it("keeps unsafe and unsupported formats download-only", () => {
    render(
      <FileList
        files={[
          {
            id: "html",
            name: "index.html",
            contentType: "text/html",
            sizeBytes: 10,
          },
          {
            id: "svg",
            name: "drawing.svg",
            contentType: "image/svg+xml",
            sizeBytes: 10,
          },
          {
            id: "zip",
            name: "archive.zip",
            contentType: "application/zip",
            sizeBytes: 10,
          },
        ]}
        fileURL={(id) => `/files/${id}`}
      />,
    );
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(
      screen.getAllByText(/Preview unavailable for this format/),
    ).toHaveLength(3);
    expect(screen.getAllByRole("link")).toHaveLength(3);
  });

  it("offers recovery after a failed preview without removing download access", () => {
    render(
      <FileList
        files={[
          {
            id: "photo",
            name: "photo.png",
            contentType: "image/png",
            sizeBytes: 10,
          },
        ]}
        fileURL={() => "/photo"}
      />,
    );
    fireEvent.click(screen.getByRole("button", { name: "Preview photo.png" }));
    fireEvent.error(screen.getByRole("img"));
    expect(screen.getByRole("alert")).toHaveTextContent("download the file");
    expect(screen.getByRole("link", { name: "photo.png" })).toHaveAttribute(
      "href",
      "/photo",
    );
    fireEvent.click(
      screen.getByRole("button", { name: "Hide preview of photo.png" }),
    );
    fireEvent.click(screen.getByRole("button", { name: "Preview photo.png" }));
    fireEvent.load(screen.getByRole("img"));
    expect(screen.queryByRole("alert")).not.toBeInTheDocument();
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("does not offer downloads or previews for incomplete batches", () => {
    render(
      <FileList
        files={[
          {
            id: "photo",
            name: "photo.png",
            contentType: "image/png",
            sizeBytes: 10,
          },
        ]}
      />,
    );
    expect(screen.getByText("photo.png")).toBeInTheDocument();
    expect(screen.queryByRole("button")).not.toBeInTheDocument();
    expect(screen.queryByRole("link")).not.toBeInTheDocument();
  });
});
