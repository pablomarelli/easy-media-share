import Uppy from "@uppy/core";
import { describe, expect, it, vi } from "vitest";
import type { OwnerShare } from "./api";
import { APIError } from "./api";
import {
  cancelShareUpload,
  destroyShareUppy,
  installBatchCancellationHandlers,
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

  it("exposes a created manifest even if its files disappear", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const fileID = uppy.addFile({
      name: "cancel.txt",
      type: "text/plain",
      data: new Blob(["cancel"]),
    });
    const created = vi.fn(() => uppy.cancelAll());
    const create = vi.fn().mockResolvedValue(
      ownerShare({
        id: "pending-share",
        files: [expectedFile("expected", 0, "cancel.txt", 6)],
      }),
    );

    await expect(
      prepareShareUpload(uppy, [fileID], create, created),
    ).resolves.toBe("pending-share");
    expect(created).toHaveBeenCalledWith("pending-share");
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

  it("reconciles ambiguous upload cancellation", async () => {
    const deletionError = new TypeError("connection lost");
    const remove = vi.fn().mockRejectedValue(deletionError);
    const load = vi
      .fn()
      .mockResolvedValue(ownerShare({ status: "cleanup_pending" }));
    await expect(cancelShareUpload("share-1", remove, load)).resolves.toBe(
      undefined,
    );

    load.mockRejectedValueOnce(new APIError("not found", 404));
    await expect(cancelShareUpload("share-1", remove, load)).resolves.toBe(
      undefined,
    );

    load.mockResolvedValueOnce(ownerShare({ status: "pending" }));
    await expect(cancelShareUpload("share-1", remove, load)).rejects.toBe(
      deletionError,
    );
  });

  it("deduplicates whole-batch cancellation and ignores teardown", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    let requested = false;
    const requestCancellation = vi.fn(() => {
      requested = true;
    });
    const detach = installBatchCancellationHandlers(
      uppy,
      () => !requested && uppy.getFiles().length > 0,
      requestCancellation,
    );
    uppy.addFile({ name: "first.txt", data: new Blob(["first"]) });
    const secondID = uppy.addFile({
      name: "second.txt",
      data: new Blob(["second"]),
    });

    uppy.removeFile(secondID);
    await new Promise<void>((resolve) => queueMicrotask(resolve));
    expect(requestCancellation).toHaveBeenCalledTimes(1);
    expect(uppy.getFiles()).toHaveLength(0);

    requested = false;
    uppy.addFile({ name: "third.txt", data: new Blob(["third"]) });
    uppy.cancelAll();
    expect(requestCancellation).toHaveBeenCalledTimes(2);

    requested = false;
    uppy.addFile({ name: "unmounted.txt", data: new Blob(["unmounted"]) });
    destroyShareUppy(uppy);
    expect(requestCancellation).toHaveBeenCalledTimes(2);
    detach();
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
