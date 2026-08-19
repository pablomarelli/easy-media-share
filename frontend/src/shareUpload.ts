import Uppy from "@uppy/core";
import {
  createShare,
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

type ShareUppy = Uppy<ShareUploadMeta, Record<string, never>>;
type CreateShare = (files: ShareFileInput[]) => Promise<OwnerShare>;
type LoadShare = (id: string) => Promise<OwnerShare>;

export async function prepareShareUpload(
  uppy: ShareUppy,
  fileIDs: string[],
  create: CreateShare = createShare,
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
