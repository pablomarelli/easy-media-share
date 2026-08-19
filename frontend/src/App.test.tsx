import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";
import { afterEach, describe, expect, it, vi } from "vitest";
import { App } from "./App";

afterEach(() => {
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
