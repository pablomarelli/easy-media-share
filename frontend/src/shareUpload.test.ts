import Uppy from "@uppy/core";
import Tus from "@uppy/tus";
import { defaultOptions as tusDefaults } from "tus-js-client";
import { describe, expect, it, vi } from "vitest";
import type { OwnerShare } from "./api";
import { APIError } from "./api";
import {
  cancelShareUpload,
  destroyShareUppy,
  installBatchCancellationHandlers,
  prepareShareUpload,
  publishedShareFor,
  restoredShareFor,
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

  it("restores only an owner share matching the complete persisted manifest", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const firstID = uppy.addFile({
      name: "first.txt",
      type: "text/plain",
      data: new Blob(["first"]),
      meta: {
        shareId: "share-1",
        expectedFileId: "expected-1",
        uploadAttemptId: "attempt-1",
      },
    });
    uppy.addFile({
      name: "second.txt",
      type: "text/plain",
      data: new Blob(["second"]),
      meta: {
        shareId: "share-1",
        expectedFileId: "expected-2",
        uploadAttemptId: "attempt-2",
      },
    });
    const pending = ownerShare({
      id: "share-1",
      files: [
        expectedFile("expected-1", 0, "first.txt", 5),
        expectedFile("expected-2", 1, "second.txt", 6),
      ],
    });
    const load = vi.fn().mockResolvedValue(pending);

    await expect(restoredShareFor(uppy, load)).resolves.toEqual({
      share: pending,
      hasGhostFiles: false,
    });
    expect(load).toHaveBeenCalledWith("share-1");

    uppy.setFileMeta(firstID, { expectedFileId: "expected-2" });
    await expect(restoredShareFor(uppy, load)).resolves.toBeNull();
  });

  it("isolates tus resume URLs by manifest file and upload attempt", async () => {
    const addUpload = vi
      .spyOn(tusDefaults.urlStorage, "addUpload")
      .mockResolvedValue("storage-key");
    const findUploads = vi
      .spyOn(tusDefaults.urlStorage, "findUploadsByFingerprint")
      .mockResolvedValue([]);
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const firstID = uppy.addFile({
      name: "first.txt",
      type: "text/plain",
      data: new Blob(["same"]),
    });
    const secondID = uppy.addFile({
      name: "second.txt",
      type: "text/plain",
      data: new Blob(["same"]),
    });
    const pending = ownerShare({
      files: [
        expectedFile("expected-1", 0, "first.txt", 4),
        expectedFile("expected-2", 1, "second.txt", 4),
      ],
    });
    await prepareShareUpload(uppy, [firstID, secondID], async () => pending);

    const firstStorage = uppy.getFile(firstID).tus?.urlStorage;
    const secondStorage = uppy.getFile(secondID).tus?.urlStorage;
    expect(firstStorage).toBeDefined();
    expect(secondStorage).toBeDefined();
    const upload = {
      size: 4,
      metadata: {},
      creationTime: new Date().toISOString(),
      urlStorageKey: "",
      uploadUrl: "/api/uploads/upload-1",
      parallelUploadUrls: null,
    };
    await firstStorage!.addUpload("uppy-file-id", upload);
    await firstStorage!.findUploadsByFingerprint("uppy-file-id");
    await secondStorage!.findUploadsByFingerprint("uppy-file-id");

    expect(addUpload).toHaveBeenCalledWith(
      expect.stringMatching(/^easy-media-share:share-1:expected-1:/),
      upload,
    );
    const firstFingerprint = findUploads.mock.calls[0][0];
    const secondFingerprint = findUploads.mock.calls[1][0];
    expect(firstFingerprint).toMatch(/^easy-media-share:share-1:expected-1:/);
    expect(secondFingerprint).toMatch(/^easy-media-share:share-1:expected-2:/);
    expect(firstFingerprint).not.toBe(secondFingerprint);
  });

  it("reports recovered files that must be reselected", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const fileID = uppy.addFile({
      name: "large.bin",
      type: "application/octet-stream",
      data: new Blob(["large"]),
      meta: {
        shareId: "share-1",
        expectedFileId: "expected-1",
        uploadAttemptId: "attempt-1",
      },
    });
    uppy.setFileState(fileID, { isGhost: true });
    const pending = ownerShare({
      files: [
        {
          ...expectedFile("expected-1", 0, "large.bin", 5),
          contentType: "application/octet-stream",
        },
      ],
    });

    await expect(
      restoredShareFor(uppy, vi.fn().mockResolvedValue(pending)),
    ).resolves.toEqual({ share: pending, hasGhostFiles: true });
  });

  it("retains completed files while restoring an interrupted batch", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>();
    const completedID = uppy.addFile({
      name: "complete.txt",
      type: "text/plain",
      data: new Blob(["complete"]),
      meta: {
        shareId: "share-1",
        expectedFileId: "expected-1",
        uploadAttemptId: "attempt-1",
      },
    });
    const interruptedID = uppy.addFile({
      name: "interrupted.txt",
      type: "text/plain",
      data: new Blob(["interrupted"]),
      meta: {
        shareId: "share-1",
        expectedFileId: "expected-2",
        uploadAttemptId: "attempt-2",
      },
    });
    uppy.setFileState(completedID, {
      progress: {
        uploadStarted: Date.now(),
        uploadComplete: true,
        complete: true,
        bytesUploaded: 8,
        bytesTotal: 8,
        percentage: 100,
      },
    });
    uppy.setFileState(interruptedID, { isGhost: true });
    const pending = ownerShare({
      completedFiles: 1,
      files: [
        expectedFile("expected-1", 0, "complete.txt", 8),
        expectedFile("expected-2", 1, "interrupted.txt", 11),
      ],
    });

    await expect(
      restoredShareFor(uppy, vi.fn().mockResolvedValue(pending)),
    ).resolves.toEqual({ share: pending, hasGhostFiles: true });
    expect(uppy.getFile(completedID).progress.uploadComplete).toBe(true);
  });

  it("deduplicates whole-batch cancellation and ignores teardown", async () => {
    const uppy = new Uppy<ShareUploadMeta, Record<string, never>>().use(Tus, {
      endpoint: "/api/uploads/",
    });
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
    const unmountedID = uppy.addFile({
      name: "unmounted.txt",
      data: new Blob(["unmounted"]),
    });
    const abort = vi.fn().mockResolvedValue(undefined);
    const removeEvents = vi.fn();
    const tus = uppy.getPlugin("Tus")!;
    tus.uploaders[unmountedID] = { abort } as never;
    tus.uploaderEvents[unmountedID] = { remove: removeEvents } as never;
    destroyShareUppy(uppy);
    expect(requestCancellation).toHaveBeenCalledTimes(2);
    expect(abort).toHaveBeenCalledTimes(1);
    expect(abort).not.toHaveBeenCalledWith(true);
    expect(removeEvents).toHaveBeenCalledTimes(1);
    expect(tus.requests.isPaused).toBe(true);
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
