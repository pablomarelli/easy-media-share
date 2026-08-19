import Uppy from "@uppy/core";
import { describe, expect, it, vi } from "vitest";
import type { OwnerShare } from "./api";
import {
  prepareShareUpload,
  publishedShareFor,
  type ShareUploadMeta,
} from "./shareUpload";

describe("share upload coordinator", () => {
  it("creates a manifest before assigning tus metadata", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const firstID = uppy.addFile({
      name: "first.txt",
      type: "text/plain",
      data: new Blob(["first"]),
    });
    const secondID = uppy.addFile({
      name: "second.txt",
      type: "text/plain",
      data: new Blob(["second"]),
    });
    const create = vi.fn().mockResolvedValue(
      ownerShare({
        id: "share-1",
        files: [
          expectedFile("expected-1", 0, "first.txt", 5),
          expectedFile("expected-2", 1, "second.txt", 6),
        ],
      }),
    );

    const shareID = await prepareShareUpload(uppy, [firstID, secondID], create);

    expect(create).toHaveBeenCalledWith([
      { name: "first.txt", contentType: "text/plain", sizeBytes: 5 },
      { name: "second.txt", contentType: "text/plain", sizeBytes: 6 },
    ]);
    expect(shareID).toBe("share-1");
    expect(uppy.getFile(firstID).meta).toMatchObject({
      shareId: "share-1",
      expectedFileId: "expected-1",
    });
    expect(uppy.getFile(secondID).meta).toMatchObject({
      shareId: "share-1",
      expectedFileId: "expected-2",
    });
  });

  it("reveals a link only after failure-free backend activation", async () => {
    const load = vi.fn().mockResolvedValue(
      ownerShare({
        id: "share-1",
        status: "active",
        publicPath: "/s/public-token",
      }),
    );

    expect(
      await publishedShareFor(
        { successful: [{}], failed: [{}] },
        "share-1",
        load,
      ),
    ).toBeNull();
    expect(load).not.toHaveBeenCalled();

    const active = await publishedShareFor(
      { successful: [{}], failed: [] },
      "share-1",
      load,
    );
    expect(active?.publicPath).toBe("/s/public-token");
  });
});

function ownerShare(overrides: Partial<OwnerShare> = {}): OwnerShare {
  return {
    id: "share-1",
    status: "pending",
    title: "Shared files",
    message: "",
    expiresAt: null,
    files: [],
    completedFiles: 0,
    ...overrides,
  };
}

function expectedFile(
  id: string,
  position: number,
  name: string,
  sizeBytes: number,
) {
  return { id, position, name, contentType: "text/plain", sizeBytes };
}
