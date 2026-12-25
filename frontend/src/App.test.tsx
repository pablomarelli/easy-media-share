import { cleanup, fireEvent, render, screen } from "@testing-library/react";
import Uppy from "@uppy/core";
import { StrictMode } from "react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App, prepareRecoveryServiceWorker } from "./App";
import type { ShareUploadMeta } from "./shareUpload";

afterEach(() => {
  cleanup();
  vi.useRealTimers();
  vi.restoreAllMocks();
  localStorage.clear();
  vi.unstubAllGlobals();
});

describe("App", () => {
  it("waits for the recovery service worker to control the page", async () => {
    let controllerChanged: () => void = () => undefined;
    const serviceWorker = {
      controller: null as { scriptURL: string } | null,
      ready: Promise.resolve({}),
      register: vi.fn().mockResolvedValue({}),
      addEventListener: vi.fn((event: string, listener: () => void) => {
        if (event === "controllerchange") controllerChanged = listener;
      }),
      removeEventListener: vi.fn(),
    };
    vi.stubGlobal("navigator", { serviceWorker });

    const ready = prepareRecoveryServiceWorker();
    await vi.waitFor(() =>
      expect(serviceWorker.addEventListener).toHaveBeenCalledWith(
        "controllerchange",
        expect.any(Function),
      ),
    );
    serviceWorker.controller = {
      scriptURL: new URL("/sw.js", window.location.href).href,
    };
    controllerChanged();

    await expect(ready).resolves.toBe(true);
    expect(serviceWorker.register).toHaveBeenCalledWith("/sw.js", {
      type: "module",
    });
  });

  it("renders the dashboard and reports a healthy server", async () => {
    mockAPI();

    render(
      <StrictMode>
        <MemoryRouter>
          <App />
        </MemoryRouter>
      </StrictMode>,
    );

    expect(await screen.findByText("online")).toBeInTheDocument();
    expect(screen.getByText("Local Developer")).toBeInTheDocument();
    expect(await screen.findByLabelText("Upload files")).toBeInTheDocument();
    expect(
      await screen.findByRole("heading", { name: "Your shares" }),
    ).toBeInTheDocument();
    expect(screen.getByText("Summer trip")).toBeInTheDocument();
    expect(
      screen.getByRole("link", { name: "Summer trip" }).querySelector("img"),
    ).toHaveAttribute(
      "src",
      "/api/shares/active-share/files/active-image?thumbnail=1",
    );
    fireEvent.change(screen.getByLabelText("Search shares"), {
      target: { value: "Summer" },
    });
    expect(screen.getByText("Summer trip")).toBeInTheDocument();
    expect(screen.queryByText("Paused share")).not.toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Search shares"), {
      target: { value: "" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Revoked" }));
    expect(screen.getByText("Paused share")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Expired" }));
    expect(screen.getByText("Old files")).toBeInTheDocument();
    expect(screen.queryByText("Summer trip")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Deleting" }));
    expect(screen.getByText("Deleting share")).toBeInTheDocument();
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

  it("keeps the upload workspace mounted across owner routes", async () => {
    mockAPI();
    render(
      <StrictMode>
        <MemoryRouter>
          <App />
        </MemoryRouter>
      </StrictMode>,
    );

    const uploadArea = await screen.findByLabelText("Upload files");
    fireEvent.click(screen.getByRole("link", { name: "About" }));
    expect(uploadArea).not.toBeVisible();
    expect(
      screen.getByRole("heading", {
        name: "Reliable uploads, even when the connection is not.",
      }),
    ).toBeInTheDocument();

    fireEvent.click(screen.getByRole("link", { name: "Dashboard" }));
    expect(screen.getByLabelText("Upload files")).toBe(uploadArea);
    expect(uploadArea).toBeVisible();
  });

  it("validates an interrupted browser batch before offering recovery", async () => {
    storeInterruptedUpload();
    const fetch = vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares/share-1")) {
        return Promise.resolve(
          Response.json({
            id: "share-1",
            status: "pending",
            title: "Shared files",
            message: "",
            expiresAt: null,
            files: [
              {
                id: "expected-1",
                position: 0,
                name: "resume.txt",
                contentType: "text/plain",
                sizeBytes: 6,
              },
            ],
            completedFiles: 0,
          }),
        );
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
      if (url.endsWith("/api/shares")) {
        return Promise.resolve(Response.json([]));
      }
      return Promise.resolve(userResponse());
    });

    render(
      <StrictMode>
        <MemoryRouter>
          <App />
        </MemoryRouter>
      </StrictMode>,
    );

    expect(
      await screen.findByText(/some local files could not be recovered/i),
    ).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "Cancel upload batch" }),
    ).toBeInTheDocument();
    expect(fetch).toHaveBeenCalledWith("/api/shares/share-1", {
      signal: undefined,
      headers: { Accept: "application/json" },
    });
  });

  it("keeps interrupted data when ownership cannot be distinguished", async () => {
    storeInterruptedUpload();
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares/share-1")) {
        return Promise.resolve(new Response(null, { status: 404 }));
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
      if (url.endsWith("/api/shares")) {
        return Promise.resolve(Response.json([]));
      }
      return Promise.resolve(userResponse());
    });

    render(
      <MemoryRouter>
        <App />
      </MemoryRouter>,
    );

    expect(
      await screen.findByText(/browser data has been kept/i),
    ).toBeInTheDocument();
    expect(
      localStorage.getItem("uppyState:easy-media-share-upload"),
    ).not.toBeNull();
    expect(
      screen.getByRole("button", { name: "Discard browser data" }),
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
    fireEvent.click(screen.getByRole("button", { name: "Preview photo.jpg" }));
    expect(screen.getByRole("img", { name: "photo.jpg" })).toHaveAttribute(
      "src",
      "/api/public/shares/public-token/files/file-1?preview=1",
    );
    expect(fetch).toHaveBeenCalledTimes(1);
  });

  it("previews revoked shares privately from the owner dashboard", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares/share-1")) {
        return Promise.resolve(
          Response.json({
            id: "share-1",
            status: "revoked",
            title: "Private preview",
            message: "",
            expiresAt: null,
            completedFiles: 1,
            files: [
              {
                id: "expected-photo",
                position: 0,
                name: "photo.png",
                contentType: "image/png",
                sizeBytes: 1024,
              },
            ],
          }),
        );
      }
      if (url.endsWith("/api/shares"))
        return Promise.resolve(Response.json([]));
      if (url.endsWith("/api/uploads/config"))
        return Promise.resolve(
          Response.json({
            maxFileSize: 1024,
            maxDropSize: 2048,
            maxFilesPerDrop: 2,
            chunkSize: 512,
          }),
        );
      return Promise.resolve(userResponse());
    });
    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );
    fireEvent.click(
      await screen.findByRole("button", { name: "Preview photo.png" }),
    );
    expect(screen.getByRole("img", { name: "photo.png" })).toHaveAttribute(
      "src",
      "/api/shares/share-1/files/expected-photo?preview=1",
    );
    expect(screen.getByRole("link", { name: "photo.png" })).toHaveAttribute(
      "href",
      "/api/shares/share-1/files/expected-photo",
    );
  });

  it("edits and restores an expired share", async () => {
    let updates = 0;
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        if (url.endsWith("/api/shares/share-1") && init?.method === "PATCH") {
          updates += 1;
          return Promise.resolve(
            Response.json({
              id: "share-1",
              status: updates === 1 ? "expired" : "active",
              title: "Restored files",
              message: "Updated message",
              expiresAt: updates === 1 ? 1787486400 : null,
              files: [
                {
                  id: "file-1",
                  position: 0,
                  name: "archive.zip",
                  contentType: "application/zip",
                  sizeBytes: 10,
                },
              ],
              completedFiles: 1,
              ...(updates === 1
                ? {}
                : {
                    publicToken: "same-token",
                    publicPath: "/s/same-token",
                  }),
            }),
          );
        }
        if (url.endsWith("/api/shares/share-1")) {
          return Promise.resolve(
            Response.json({
              id: "share-1",
              status: "expired",
              title: "Old files",
              message: "",
              expiresAt: 1787486400,
              files: [],
              completedFiles: 1,
            }),
          );
        }
        if (url.endsWith("/api/shares"))
          return Promise.resolve(Response.json([]));
        if (url.endsWith("/api/uploads/config")) {
          return Promise.resolve(
            Response.json({
              maxFileSize: 10,
              maxDropSize: 20,
              maxFilesPerDrop: 2,
              chunkSize: 5,
            }),
          );
        }
        return Promise.resolve(userResponse());
      });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    const title = await screen.findByLabelText("Title");
    expect(
      screen.queryByRole("button", { name: "Copy link" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Rotate link" }),
    ).not.toBeInTheDocument();
    fireEvent.change(title, { target: { value: "Restored files" } });
    fireEvent.change(screen.getByLabelText("Message"), {
      target: { value: "Updated message" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    const firstPatch = await vi.waitFor(() => {
      const calls = fetch.mock.calls.filter(
        ([, init]) => init?.method === "PATCH",
      );
      expect(calls).toHaveLength(1);
      return calls[0];
    });
    expect(JSON.parse(String(firstPatch[1]?.body))).toEqual({
      title: "Restored files",
      message: "Updated message",
    });
    expect(
      screen.queryByRole("link", { name: "Open public share" }),
    ).not.toBeInTheDocument();
    await screen.findByRole("heading", { name: "Restored files" });
    await screen.findByRole("button", { name: "Save changes" });

    fireEvent.click(screen.getByLabelText("No expiration"));
    fireEvent.click(screen.getByRole("button", { name: "Save changes" }));

    expect(
      await screen.findByRole("link", { name: "Open public share" }),
    ).toHaveAttribute("href", "/s/same-token");
    const patchCalls = fetch.mock.calls.filter(
      ([, init]) => init?.method === "PATCH",
    );
    expect(patchCalls[1]?.[0]).toBe("/api/shares/share-1");
    expect(JSON.parse(String(patchCalls[1]?.[1]?.body))).toEqual({
      expiresAt: null,
    });
  });

  it("copies and rotates an active share link", async () => {
    const writeText = vi.fn().mockResolvedValue(undefined);
    vi.stubGlobal("navigator", {
      ...navigator,
      clipboard: { writeText },
    });
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        if (
          url.endsWith("/api/shares/share-1/rotate-token") &&
          init?.method === "POST"
        ) {
          return Promise.resolve(
            Response.json({
              publicToken: "new-token",
              publicPath: "/s/new-token",
            }),
          );
        }
        if (url.endsWith("/api/shares/share-1")) {
          return Promise.resolve(Response.json(ownerShare("old-token")));
        }
        if (url.endsWith("/api/shares"))
          return Promise.resolve(Response.json([]));
        if (url.endsWith("/api/uploads/config")) {
          return Promise.resolve(
            Response.json({
              maxFileSize: 10,
              maxDropSize: 20,
              maxFilesPerDrop: 2,
              chunkSize: 5,
            }),
          );
        }
        return Promise.resolve(userResponse());
      });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(await screen.findByRole("button", { name: "Copy link" }));
    await vi.waitFor(() =>
      expect(writeText).toHaveBeenCalledWith(
        `${window.location.origin}/s/old-token`,
      ),
    );
    expect(await screen.findByText("Link copied.")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Rotate link" }));
    expect(
      await screen.findByRole("link", { name: "Open public share" }),
    ).toHaveAttribute("href", "/s/new-token");
    expect(fetch).toHaveBeenCalledWith(
      "/api/shares/share-1/rotate-token",
      expect.objectContaining({ method: "POST" }),
    );

    fireEvent.click(screen.getByRole("button", { name: "Copy link" }));
    await vi.waitFor(() =>
      expect(writeText).toHaveBeenLastCalledWith(
        `${window.location.origin}/s/new-token`,
      ),
    );
  });

  it("revokes and reactivates the same share link", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    let access = "active";
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        if (
          url.endsWith("/api/shares/share-1/access") &&
          init?.method === "PUT"
        ) {
          const requested = JSON.parse(String(init.body)) as { status: string };
          access = requested.status;
          return Promise.resolve(
            Response.json({
              status: access,
              publicToken: access === "active" ? "same-token" : "",
              publicPath: access === "active" ? "/s/same-token" : "",
            }),
          );
        }
        if (url.endsWith("/api/shares/share-1")) {
          return Promise.resolve(
            Response.json({ ...ownerShare("same-token"), status: access }),
          );
        }
        if (url.endsWith("/api/shares"))
          return Promise.resolve(Response.json([]));
        if (url.endsWith("/api/uploads/config")) {
          return Promise.resolve(
            Response.json({
              maxFileSize: 10,
              maxDropSize: 20,
              maxFilesPerDrop: 2,
              chunkSize: 5,
            }),
          );
        }
        return Promise.resolve(userResponse());
      });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(
      await screen.findByRole("button", { name: "Revoke access" }),
    );
    expect(await screen.findByText("revoked")).toBeInTheDocument();
    expect(screen.queryByLabelText("Public link")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Reactivate share" }));
    expect(await screen.findByLabelText("Public link")).toHaveValue(
      `${window.location.origin}/s/same-token`,
    );
    expect(fetch).toHaveBeenCalledWith(
      "/api/shares/share-1/access",
      expect.objectContaining({
        method: "PUT",
        body: JSON.stringify({ status: "active" }),
      }),
    );
  });

  it("hides stale link controls when an active share reaches expiration", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares/share-1")) {
        return Promise.resolve(
          Response.json({
            ...ownerShare("expired-token"),
            expiresAt: Math.floor(Date.now() / 1000) - 1,
          }),
        );
      }
      if (url.endsWith("/api/shares"))
        return Promise.resolve(Response.json([]));
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
          }),
        );
      }
      return Promise.resolve(userResponse());
    });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    expect(await screen.findByText("expired")).toBeInTheDocument();
    expect(screen.queryByLabelText("Public link")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Copy link" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Rotate link" }),
    ).not.toBeInTheDocument();
  });

  it("withholds a link when rotation cannot be confirmed", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    let ownerLoads = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = String(input);
      if (
        url.endsWith("/api/shares/share-1/rotate-token") &&
        init?.method === "POST"
      ) {
        return Promise.reject(new TypeError("connection lost"));
      }
      if (url.endsWith("/api/shares/share-1")) {
        ownerLoads += 1;
        return ownerLoads === 1
          ? Promise.resolve(Response.json(ownerShare("old-token")))
          : Promise.reject(new TypeError("connection lost"));
      }
      if (url.endsWith("/api/shares"))
        return Promise.resolve(Response.json([]));
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
          }),
        );
      }
      return Promise.resolve(userResponse());
    });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(await screen.findByRole("button", { name: "Rotate link" }));
    expect(
      await screen.findByText(
        "The current link could not be confirmed. Reload before sharing it.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Public link")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("link", { name: "Open public share" }),
    ).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Rotate link" }),
    ).not.toBeInTheDocument();
  });

  it("permanently deletes a share and locks its controls", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        if (url.endsWith("/api/shares/share-1") && init?.method === "DELETE") {
          return Promise.resolve(
            Response.json(
              { id: "share-1", status: "cleanup_pending" },
              { status: 202 },
            ),
          );
        }
        if (url.endsWith("/api/shares/share-1")) {
          return Promise.resolve(Response.json(ownerShare("public-token")));
        }
        if (url.endsWith("/api/shares")) {
          return Promise.resolve(Response.json([]));
        }
        if (url.endsWith("/api/uploads/config")) {
          return Promise.resolve(
            Response.json({
              maxFileSize: 10,
              maxDropSize: 20,
              maxFilesPerDrop: 2,
              chunkSize: 5,
            }),
          );
        }
        return Promise.resolve(userResponse());
      });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(
      await screen.findByRole("button", {
        name: "Permanently delete share",
      }),
    );
    expect(window.confirm).toHaveBeenCalledWith(
      "Permanently delete this share? Its public link will stop working immediately and its files cannot be recovered.",
    );
    expect(await screen.findByText("cleanup_pending")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Deletion queued. The public link is private while files and metadata are removed.",
      ),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Title")).not.toBeInTheDocument();
    expect(screen.queryByLabelText("Public link")).not.toBeInTheDocument();
    expect(
      screen.queryByRole("button", { name: "Permanently delete share" }),
    ).not.toBeInTheDocument();
    expect(fetch).toHaveBeenCalledWith("/api/shares/share-1", {
      method: "DELETE",
      headers: { Accept: "application/json" },
    });
  });

  it("cancels a pending upload batch with destructive wording", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    const fetch = vi
      .spyOn(globalThis, "fetch")
      .mockImplementation((input, init) => {
        const url = String(input);
        if (url.endsWith("/api/shares/share-1") && init?.method === "DELETE") {
          return Promise.resolve(
            Response.json(
              { id: "share-1", status: "cleanup_pending" },
              { status: 202 },
            ),
          );
        }
        if (url.endsWith("/api/shares/share-1")) {
          return Promise.resolve(
            Response.json({
              ...ownerShare(""),
              status: "pending",
              publicToken: undefined,
              publicPath: undefined,
            }),
          );
        }
        if (url.endsWith("/api/shares")) {
          return Promise.resolve(Response.json([]));
        }
        if (url.endsWith("/api/uploads/config")) {
          return Promise.resolve(
            Response.json({
              maxFileSize: 10,
              maxDropSize: 20,
              maxFilesPerDrop: 2,
              chunkSize: 5,
            }),
          );
        }
        return Promise.resolve(userResponse());
      });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(
      await screen.findByRole("button", { name: "Cancel upload batch" }),
    );
    expect(window.confirm).toHaveBeenCalledWith(
      "Cancel this upload batch? Uploaded portions and completed files will be permanently removed.",
    );
    expect(await screen.findByText("cleanup_pending")).toBeInTheDocument();
    expect(
      screen.getByText(
        "Cancellation queued. Uploaded portions and completed files are being removed.",
      ),
    ).toBeInTheDocument();
    expect(fetch).toHaveBeenCalledWith("/api/shares/share-1", {
      method: "DELETE",
      headers: { Accept: "application/json" },
    });
  });

  it("returns to the dashboard when an ambiguous deletion already finalized", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    let detailLoads = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/shares/share-1") && init?.method === "DELETE") {
        return Promise.reject(new TypeError("connection lost"));
      }
      if (url.endsWith("/api/shares/share-1")) {
        detailLoads += 1;
        return detailLoads === 1
          ? Promise.resolve(Response.json(ownerShare("public-token")))
          : Promise.resolve(new Response(null, { status: 404 }));
      }
      if (url.endsWith("/api/shares")) {
        return Promise.resolve(Response.json([]));
      }
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
          }),
        );
      }
      return Promise.resolve(userResponse());
    });

    render(
      <MemoryRouter initialEntries={["/shares/share-1"]}>
        <App />
      </MemoryRouter>,
    );

    fireEvent.click(
      await screen.findByRole("button", {
        name: "Permanently delete share",
      }),
    );
    expect(
      await screen.findByRole("heading", {
        name: "Your shares",
      }),
    ).toBeInTheDocument();
    expect(screen.queryByLabelText("Title")).not.toBeInTheDocument();
  });

  it("removes finalized cleanup entries from the dashboard", async () => {
    vi.useFakeTimers();
    let shareLoads = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares")) {
        shareLoads += 1;
        return Promise.resolve(
          Response.json(
            shareLoads === 1
              ? [
                  {
                    id: "cleanup-share",
                    status: "cleanup_pending",
                    title: "Deleting share",
                    expiresAt: null,
                    createdAt: 1,
                    expectedFiles: 1,
                    completedFiles: 1,
                  },
                ]
              : [],
          ),
        );
      }
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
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

    await vi.waitFor(() =>
      expect(screen.getByText("Deleting share")).toBeInTheDocument(),
    );
    await vi.advanceTimersByTimeAsync(5_000);
    await vi.waitFor(() =>
      expect(screen.queryByText("Deleting share")).not.toBeInTheDocument(),
    );
    expect(shareLoads).toBe(2);
  });

  it("removes automatically cleaned expired shares from the dashboard", async () => {
    vi.useFakeTimers();
    let shareLoads = 0;
    let slowRequestAborted = false;
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/shares")) {
        shareLoads += 1;
        if (shareLoads === 1) {
          return Promise.resolve(
            Response.json([
              {
                id: "expired-share",
                status: "expired",
                title: "Expired share",
                expiresAt: Math.floor(Date.now() / 1000) - 24 * 60 * 60,
                createdAt: 1,
                expectedFiles: 1,
                completedFiles: 1,
              },
            ]),
          );
        }
        init?.signal?.addEventListener("abort", () => {
          slowRequestAborted = true;
        });
        return new Promise((resolve) => {
          window.setTimeout(() => resolve(Response.json([])), 6_000);
        });
      }
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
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

    await vi.waitFor(() =>
      expect(screen.getByText("Expired share")).toBeInTheDocument(),
    );
    await vi.advanceTimersByTimeAsync(0);
    await vi.advanceTimersByTimeAsync(5_000);
    await vi.waitFor(() => expect(shareLoads).toBe(2));
    await vi.advanceTimersByTimeAsync(5_000);
    expect(screen.getByText("Expired share")).toBeInTheDocument();
    expect(shareLoads).toBe(2);
    await vi.advanceTimersByTimeAsync(1_000);
    await vi.waitFor(() =>
      expect(screen.queryByText("Expired share")).not.toBeInTheDocument(),
    );
    expect(shareLoads).toBe(2);
    expect(slowRequestAborted).toBe(false);
  });

  it("refreshes owner shares at expiration and at the grace deadline", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-08-26T12:00:00Z"));
    const expiresAt = Math.floor(Date.now() / 1000) + 10;
    let shareLoads = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares")) {
        shareLoads += 1;
        const shares =
          shareLoads === 1
            ? [
                {
                  id: "expiring-share",
                  status: "active",
                  title: "Expiring share",
                  expiresAt,
                  createdAt: 1,
                  expectedFiles: 1,
                  completedFiles: 1,
                  publicPath: "/s/token",
                },
              ]
            : shareLoads === 2
              ? [
                  {
                    id: "expiring-share",
                    status: "expired",
                    title: "Expiring share",
                    expiresAt,
                    createdAt: 1,
                    expectedFiles: 1,
                    completedFiles: 1,
                  },
                ]
              : [];
        return Promise.resolve(Response.json(shares));
      }
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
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

    await vi.waitFor(() =>
      expect(screen.getByText("Expiring share")).toBeInTheDocument(),
    );
    await vi.advanceTimersByTimeAsync(10_000);
    await vi.waitFor(() => expect(shareLoads).toBe(2));
    expect(screen.getByText("Expiring share")).toBeInTheDocument();

    await vi.advanceTimersByTimeAsync(24 * 60 * 60 * 1000);
    await vi.waitFor(() =>
      expect(screen.queryByText("Expiring share")).not.toBeInTheDocument(),
    );
    expect(shareLoads).toBe(3);
  });

  it("bounds refreshes when the browser clock is ahead", async () => {
    vi.useFakeTimers();
    vi.setSystemTime(new Date("2026-08-26T12:00:00Z"));
    let shareLoads = 0;
    vi.spyOn(globalThis, "fetch").mockImplementation((input) => {
      const url = String(input);
      if (url.endsWith("/api/shares")) {
        shareLoads += 1;
        return Promise.resolve(
          Response.json([
            {
              id: "clock-skew-share",
              status: "active",
              title: "Clock skew share",
              expiresAt: Math.floor(Date.now() / 1000) - 1,
              createdAt: 1,
              expectedFiles: 1,
              completedFiles: 1,
              publicPath: "/s/token",
            },
          ]),
        );
      }
      if (url.endsWith("/api/uploads/config")) {
        return Promise.resolve(
          Response.json({
            maxFileSize: 10,
            maxDropSize: 20,
            maxFilesPerDrop: 2,
            chunkSize: 5,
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

    await vi.waitFor(() =>
      expect(screen.getByText("Clock skew share")).toBeInTheDocument(),
    );
    await vi.advanceTimersByTimeAsync(0);
    expect(shareLoads).toBe(1);
    await vi.advanceTimersByTimeAsync(4_999);
    expect(shareLoads).toBe(1);
    await vi.advanceTimersByTimeAsync(1);
    await vi.waitFor(() => expect(shareLoads).toBe(2));
  });

  it("manages native CLI API tokens from the devices page", async () => {
    vi.spyOn(window, "confirm").mockReturnValue(true);
    let tokens = [
      {
        id: "tok-1",
        name: "Workstation",
        prefix: "ems_existing",
        createdAt: "2026-08-25T10:00:00Z",
        lastUsedAt: null,
      },
    ];
    vi.spyOn(globalThis, "fetch").mockImplementation((input, init) => {
      const url = String(input);
      if (url.endsWith("/api/tokens") && init?.method === "POST") {
        const body = JSON.parse(String(init.body)) as { name: string };
        const created = {
          id: "tok-2",
          name: body.name,
          prefix: "ems_new12345",
          token: "ems_new12345secret",
          createdAt: "2026-08-26T10:00:00Z",
          lastUsedAt: null,
        };
        tokens = [created, ...tokens];
        return Promise.resolve(Response.json(created, { status: 201 }));
      }
      if (url.endsWith("/api/tokens/tok-2") && init?.method === "DELETE") {
        tokens = tokens.filter((item) => item.id !== "tok-2");
        return Promise.resolve(new Response(null, { status: 204 }));
      }
      if (url.endsWith("/api/tokens")) {
        return Promise.resolve(Response.json(tokens));
      }
      if (url.endsWith("/api/shares")) {
        return Promise.resolve(Response.json([]));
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
      <MemoryRouter initialEntries={["/devices"]}>
        <App />
      </MemoryRouter>,
    );

    expect(await screen.findByText("Workstation")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("Device name"), {
      target: { value: "MacBook Pro" },
    });
    fireEvent.click(screen.getByRole("button", { name: "Generate token" }));
    expect(await screen.findByLabelText("New API token")).toHaveValue(
      "ems_new12345secret",
    );

    const revokeButtons = screen.getAllByRole("button", { name: "Revoke" });
    fireEvent.click(revokeButtons[0]);
    await vi.waitFor(() =>
      expect(screen.queryByText("MacBook Pro")).not.toBeInTheDocument(),
    );
  });
});

function ownerShare(token: string) {
  return {
    id: "share-1",
    status: "active",
    title: "Shared files",
    message: "",
    expiresAt: Math.floor(Date.now() / 1000) + 3600,
    files: [],
    completedFiles: 0,
    publicToken: token,
    publicPath: `/s/${token}`,
  };
}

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
  const now = Math.floor(Date.now() / 1000);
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
            thumbnailFileId: "active-image",
            expiresAt: now + 3600,
            createdAt: 1787184000,
            expectedFiles: 2,
            completedFiles: 2,
            publicPath: "/s/active-token",
          },
          {
            id: "expired-share",
            status: "expired",
            title: "Old files",
            expiresAt: now - 3600,
            createdAt: 1785974400,
            expectedFiles: 1,
            completedFiles: 1,
          },
          {
            id: "revoked-share",
            status: "revoked",
            title: "Paused share",
            expiresAt: now + 3600,
            createdAt: 1785974401,
            expectedFiles: 1,
            completedFiles: 1,
          },
          {
            id: "cleanup-share",
            status: "cleanup_pending",
            title: "Deleting share",
            expiresAt: null,
            createdAt: 1785974402,
            expectedFiles: 1,
            completedFiles: 1,
          },
        ]),
      );
    }
    return Promise.resolve(userResponse());
  });
}

function storeInterruptedUpload() {
  const uppy = new Uppy<ShareUploadMeta, Record<string, never>>({
    id: "easy-media-share-upload",
  });
  const fileID = uppy.addFile({
    name: "resume.txt",
    type: "text/plain",
    data: new Blob(["resume"]),
    meta: {
      shareId: "share-1",
      expectedFileId: "expected-1",
      uploadAttemptId: "attempt-1",
    },
  });
  const { data: _data, ...file } = uppy.getFile(fileID);
  localStorage.setItem(
    "uppyState:easy-media-share-upload",
    JSON.stringify({
      expires: Date.now() + 60_000,
      metadata: {
        currentUploads: {},
        files: { [fileID]: file },
        pluginData: {},
      },
    }),
  );
  uppy.destroy();
}
