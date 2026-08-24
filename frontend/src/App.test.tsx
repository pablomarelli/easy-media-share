import { cleanup, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
});

describe("App", () => {
  it("renders the dashboard and reports a healthy server", async () => {
    mockAPI();

    render(
      <MemoryRouter>
        <App />
      </MemoryRouter>,
    );

    expect(
      screen.getByRole("heading", {
        name: "Share without handing your files to someone else.",
      }),
    ).toBeInTheDocument();
    expect(await screen.findByText("online")).toBeInTheDocument();
    expect(screen.getByText("Local Developer")).toBeInTheDocument();
    expect(
      screen.getByText("Signed in as Local Developer"),
    ).toBeInTheDocument();
    expect(await screen.findByLabelText("Upload files")).toBeInTheDocument();
  });

  it("renders a client-side route", () => {
    mockAPI();

    render(
      <MemoryRouter initialEntries={["/about"]}>
        <App />
      </MemoryRouter>,
    );

    expect(
      screen.getByRole("heading", {
        name: "Reliable uploads, even when the connection is not.",
      }),
    ).toBeInTheDocument();
  });

  it("loads a public share without calling protected APIs", async () => {
    const fetch = vi.spyOn(globalThis, "fetch").mockResolvedValue(
      Response.json({
        title: "Shared files",
        message: "",
        expiresAt: 1787788800,
        files: [
          {
            id: "file-1",
            name: "photo.jpg",
            contentType: "image/jpeg",
            sizeBytes: 1024,
          },
        ],
      }),
    );

    render(
      <MemoryRouter initialEntries={["/s/public-token"]}>
        <App />
      </MemoryRouter>,
    );

    expect(
      await screen.findByRole("heading", { name: "Shared files" }),
    ).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "photo.jpg" })).toHaveAttribute(
      "href",
      "/api/public/shares/public-token/files/file-1",
    );
    expect(
      screen.getByRole("link", { name: "Download all files" }),
    ).toHaveAttribute("href", "/api/public/shares/public-token/download");
    expect(fetch).toHaveBeenCalledTimes(1);
    expect(fetch).toHaveBeenCalledWith(
      "/api/public/shares/public-token",
      expect.anything(),
    );
  });
});

function userResponse(): Response {
  return Response.json({
    id: 1,
    username: "developer",
    email: "developer@localhost",
    displayName: "Local Developer",
    createdAt: "2026-08-04T00:00:00Z",
    lastSeenAt: "2026-08-04T00:00:00Z",
  });
}

function mockAPI() {
  vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
    const url = String(input);
    if (url.endsWith("/api/uploads/config")) {
      return Promise.resolve(
        Response.json({
          maxFileSize: 1024,
          maxDropSize: 2048,
          maxFilesPerDrop: 2,
          chunkSize: 512,
        }),
      );
    }
    return Promise.resolve(userResponse());
  });
}
