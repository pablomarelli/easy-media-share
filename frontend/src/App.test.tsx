import { cleanup, fireEvent, render, screen } from "@testing-library/react";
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
    expect(
      await screen.findByRole("heading", { name: "Your shares" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Summer trip")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Expired" }));
    expect(screen.getByText("Old files")).toBeInTheDocument();
    expect(screen.queryByText("Summer trip")).not.toBeInTheDocument();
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

  it("keeps uploads available when the share list fails", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares")) {
        return Promise.resolve(new Response(null, { status: 500 }));
      }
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

    render(
      <MemoryRouter>
        <App />
      </MemoryRouter>,
    );

    expect(await screen.findByText("online")).toBeInTheDocument();
    expect(await screen.findByLabelText("Upload files")).toBeInTheDocument();
    expect(
      await screen.findByText(
        "Shares are unavailable. Uploads are still ready.",
      ),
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
    if (url.endsWith("/api/shares")) {
      return Promise.resolve(
        Response.json([
          {
            id: "active-share",
            status: "active",
            title: "Summer trip",
            expiresAt: 1787788800,
            createdAt: 1787184000,
            expectedFiles: 2,
            completedFiles: 2,
            publicPath: "/s/active-token",
          },
          {
            id: "expired-share",
            status: "expired",
            title: "Old files",
            expiresAt: 1786579200,
            createdAt: 1785974400,
            expectedFiles: 1,
            completedFiles: 1,
          },
        ]),
      );
    }
    return Promise.resolve(userResponse());
  });
}
