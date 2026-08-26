import Uppy from "@uppy/core";
import { defaultOptions as tusDefaults } from "tus-js-client";
import {
  APIError,
  createShare,
  deleteShare,
  getShare,
  type OwnerShare,
  type ShareFileInput,
} from "./api";

export type ShareUploadMeta = {
  shareId?: string;
  expectedFileId?: string;
  uploadAttemptId?: string;
  [key: string]: unknown;
};

export type RestoredShare = {
  share: OwnerShare;
  hasGhostFiles: boolean;
};

type ShareUppy = Uppy<ShareUploadMeta, Record<string, never>>;
type CreateShare = (files: ShareFileInput[]) => Promise<OwnerShare>;
type LoadShare = (id: string) => Promise<OwnerShare>;
type DeleteShare = (id: string) => Promise<unknown>;
const destroyingUppyInstances = new WeakSet<ShareUppy>();

export function destroyShareUppy(uppy: ShareUppy): void {
  destroyingUppyInstances.add(uppy);
  const recovery = uppy.getPlugin("GoldenRetriever");
  if (recovery) uppy.removePlugin(recovery);
  const tus = uppy.getPlugin("Tus");
  if (tus) {
    tus.requests.pause();
    uppy.getFiles().forEach((file) => tus.resetUploaderReferences(file.id));
    uppy.removePlugin(tus);
  }
  uppy.destroy();
}

export function installBatchCancellationHandlers(
  uppy: ShareUppy,
  shouldCancel: () => boolean,
  requestCancellation: () => void,
): () => void {
  const onCancelAll = () => {
    if (destroyingUppyInstances.has(uppy)) return;
    if (shouldCancel()) requestCancellation();
  };
  const onFileRemoved = () => {
    if (destroyingUppyInstances.has(uppy)) return;
    if (!shouldCancel()) return;
    requestCancellation();
    queueMicrotask(() => uppy.cancelAll());
  };
  uppy.on("cancel-all", onCancelAll);
  uppy.on("file-removed", onFileRemoved);
  return () => {
    uppy.off("cancel-all", onCancelAll);
    uppy.off("file-removed", onFileRemoved);
  };
}

export async function prepareShareUpload(
  uppy: ShareUppy,
  fileIDs: string[],
  create: CreateShare = createShare,
  manifestCreated: (shareID: string) => void = () => undefined,
): Promise<string> {
  const files = fileIDs.map((id) => uppy.getFile(id));
  const existingShareID = files[0]?.meta.shareId;
  if (
    existingShareID &&
    files.every(
      (file) =>
        file.meta.shareId === existingShareID && file.meta.expectedFileId,
    )
  ) {
    files.forEach((file) => configureTusURLStorage(uppy, file.id));
    return existingShareID;
  }

  const pending = await create(
    files.map((file) => {
      if (file.size == null) {
        throw new Error(`Cannot determine the size of ${file.name}`);
      }
      return {
        name: file.name,
        contentType: file.type || "application/octet-stream",
        sizeBytes: file.size,
      };
    }),
  );
  manifestCreated(pending.id);
  if (pending.files.length !== files.length) {
    throw new Error("Share manifest does not match selected files");
  }

  files.forEach((file, position) => {
    const expected = pending.files[position];
    uppy.setFileMeta(file.id, {
      shareId: pending.id,
      expectedFileId: expected.id,
      uploadAttemptId: createAttemptID(),
    });
    configureTusURLStorage(uppy, file.id);
  });
  return pending.id;
}

function createAttemptID() {
  return (
    globalThis.crypto?.randomUUID?.() ??
    `${Date.now()}-${Math.random().toString(16).slice(2)}`
  );
}

export async function publishedShareFor(
  result: { successful?: readonly unknown[]; failed?: readonly unknown[] },
  shareID: string | null,
  load: LoadShare = getShare,
): Promise<OwnerShare | null> {
  if (
    !shareID ||
    (result.failed?.length ?? 0) > 0 ||
    (result.successful?.length ?? 0) === 0
  ) {
    return null;
  }
  const share = await load(shareID);
  return share.status === "active" && share.publicPath ? share : null;
}

export async function restoredShareFor(
  uppy: ShareUppy,
  load: LoadShare = getShare,
): Promise<RestoredShare | null> {
  const files = uppy.getFiles();
  const shareIDs = new Set(
    files
      .map((file) => file.meta.shareId)
      .filter((id) => typeof id === "string"),
  );
  if (files.length === 0 || shareIDs.size !== 1) return null;

  const shareID = [...shareIDs][0];
  if (!shareID || files.some((file) => file.meta.shareId !== shareID)) {
    return null;
  }
  const share = await load(shareID);
  if (share.status !== "pending" && share.status !== "active") return null;
  if (share.files.length !== files.length) return null;

  const expectedByID = new Map(share.files.map((file) => [file.id, file]));
  const matched = new Set<string>();
  for (const file of files) {
    const expectedID = file.meta.expectedFileId;
    const expected =
      typeof expectedID === "string" ? expectedByID.get(expectedID) : undefined;
    if (
      !expected ||
      matched.has(expected.id) ||
      typeof file.meta.uploadAttemptId !== "string" ||
      file.name !== expected.name ||
      (file.type || "application/octet-stream") !== expected.contentType ||
      file.size !== expected.sizeBytes
    ) {
      return null;
    }
    matched.add(expected.id);
    configureTusURLStorage(uppy, file.id);
  }

  return {
    share,
    hasGhostFiles: files.some(
      (file) => file.isGhost && !file.progress.uploadComplete,
    ),
  };
}

function configureTusURLStorage(uppy: ShareUppy, fileID: string) {
  const file = uppy.getFile(fileID);
  if (!file) return;
  const shareID = file.meta.shareId;
  const expectedFileID = file.meta.expectedFileId;
  const attemptID = file.meta.uploadAttemptId;
  if (!shareID || !expectedFileID || !attemptID) return;

  const fingerprint = `easy-media-share:${shareID}:${expectedFileID}:${attemptID}`;
  const storage = tusDefaults.urlStorage;
  uppy.setFileState(fileID, {
    tus: {
      ...file.tus,
      urlStorage: {
        findAllUploads: () => storage.findUploadsByFingerprint(fingerprint),
        findUploadsByFingerprint: () =>
          storage.findUploadsByFingerprint(fingerprint),
        addUpload: (_ignored, upload) => storage.addUpload(fingerprint, upload),
        removeUpload: (key) => storage.removeUpload(key),
      },
    },
  });
}

export async function cancelShareUpload(
  shareID: string,
  remove: DeleteShare = deleteShare,
  load: LoadShare = getShare,
): Promise<void> {
  try {
    await remove(shareID);
    return;
  } catch (deletionError) {
    try {
      const share = await load(shareID);
      if (share.status === "cleanup_pending") {
        return;
      }
    } catch (loadError) {
      if (loadError instanceof APIError && loadError.status === 404) {
        return;
      }
      throw loadError;
    }
    throw deletionError;
  }
}
