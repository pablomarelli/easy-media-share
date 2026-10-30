import { cleanup, fireEvent, render } from "@testing-library/react";
import { afterEach, expect, it } from "vitest";
import { ShareThumbnail } from "./ShareThumbnail";

afterEach(cleanup);

it("loads a small private thumbnail instead of the original image", () => {
  const { container } = render(
    <ShareThumbnail shareID="share/id" fileID="file/id" />,
  );
  const image = container.querySelector("img");
  expect(image).toHaveAttribute(
    "src",
    "/api/shares/share%2Fid/files/file%2Fid?thumbnail=1",
  );
  expect(image).toHaveAttribute("loading", "lazy");
  expect(image).toHaveAttribute("width", "80");
  expect(image).toHaveAttribute("height", "64");
  expect(image).toHaveAttribute("alt", "");
});

it("uses a quiet file fallback when a thumbnail is unavailable", () => {
  const { container } = render(
    <ShareThumbnail shareID="share" fileID="file" />,
  );
  const image = container.querySelector("img");
  if (!image) throw new Error("expected thumbnail");
  fireEvent.error(image);
  expect(container.querySelector("img")).toBeNull();
  expect(container.querySelector("svg")).toBeInTheDocument();
});

it("makes no image request for a share without an image", () => {
  const { container } = render(<ShareThumbnail shareID="share" />);
  expect(container.querySelector("img")).toBeNull();
});
