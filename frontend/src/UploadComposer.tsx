import { useEffect, useEffectEvent, useRef, useState } from "react";
import { NavLink } from "react-router";
import type Uppy from "@uppy/core";
import type { UppyFile } from "@uppy/core";
import { formatBytes } from "./formatBytes";
import { updateShare, type OwnerShare, type UploadConfig } from "./api";
import {
  cancelShareUpload,
  installBatchCancellationHandlers,
  prepareShareUpload,
  publishedShareFor,
  restoredShareFor,
  type ShareUploadMeta,
} from "./shareUpload";

type ExpirationPreset = "24h" | "7d" | "30d" | "never";

type ShareUppy = Uppy<ShareUploadMeta, Record<string, never>>;

export function UploadComposer({
  config,
  uppy,
  onSharePublished,
}: {
  config: UploadConfig;
  uppy: ShareUppy;
  onSharePublished: () => void;
}) {
  const [files, setFiles] = useState<
    UppyFile<ShareUploadMeta, Record<string, never>>[]
  >(() => uppy.getFiles());
  const [totalProgress, setTotalProgress] = useState(0);
  const [isUploading, setIsUploading] = useState(false);
  const [isPaused, setIsPaused] = useState(false);
  const [dragActive, setDragActive] = useState(false);
  const [restrictionError, setRestrictionError] = useState("");
  const [customTitle, setCustomTitle] = useState("");
  const [expirationPreset, setExpirationPreset] =
    useState<ExpirationPreset>("7d");
  const [published, setPublished] = useState<OwnerShare | null>(null);
  const [copiedPublished, setCopiedPublished] = useState(false);
  const [publishError, setPublishError] = useState(false);
  const [batchStarted, setBatchStarted] = useState(false);
  const [pendingShareID, setPendingShareID] = useState<string | null>(null);
  const [canceling, setCanceling] = useState(false);
  const [cancelError, setCancelError] = useState(false);
  const [cancelQueued, setCancelQueued] = useState(false);
  const [restorationStatus, setRestorationStatus] = useState<
    "idle" | "checking" | "needs_files" | "resuming" | "error" | "discarded"
  >("idle");

  const fileInputRef = useRef<HTMLInputElement>(null);
  const notifySharePublished = useEffectEvent(onSharePublished);
  const customTitleRef = useRef(customTitle);
  const expirationPresetRef = useRef(expirationPreset);
  customTitleRef.current = customTitle;
  expirationPresetRef.current = expirationPreset;

  const activeShareID = useRef<string | null>(null);
  const preparing = useRef(false);
  const cancellationRequested = useRef(false);
  const cancellationInFlight = useRef<Promise<void> | null>(null);
  const restorationInFlight = useRef<Promise<void> | null>(null);
  const retryCancellation = useRef<() => void>(() => undefined);
  const retryRestoration = useRef<() => void>(() => undefined);

  useEffect(() => {
    let disposed = false;

    const syncFiles = () => {
      if (disposed) return;
      const current = uppy.getFiles();
      setFiles(current);
      const state = uppy.getState();
      setTotalProgress(state.totalProgress ?? 0);
      const hasActive = Object.keys(state.currentUploads ?? {}).length > 0;
      setIsUploading(hasActive);
      const allPaused =
        current.length > 0 && current.every((item) => item.isPaused);
      setIsPaused(allPaused);
    };

    const cancelCurrentShare = () => {
      const shareID = activeShareID.current;
      if (!shareID) return Promise.resolve();
      if (cancellationInFlight.current) return cancellationInFlight.current;
      setCanceling(true);
      setCancelError(false);
      setCancelQueued(false);
      const cancellation = cancelShareUpload(shareID)
        .then(() => {
          if (activeShareID.current === shareID) {
            activeShareID.current = null;
            setPendingShareID(null);
            setBatchStarted(false);
            setRestorationStatus("idle");
            setIsUploading(false);
            setIsPaused(false);
          }
          setPublished(null);
          setCancelQueued(true);
          notifySharePublished();
        })
        .catch(() => setCancelError(true))
        .finally(() => {
          if (cancellationInFlight.current === cancellation) {
            cancellationInFlight.current = null;
          }
          setCanceling(false);
        });
      cancellationInFlight.current = cancellation;
      return cancellation;
    };

    const restoreCurrentBatch = () => {
      if (restorationInFlight.current) return restorationInFlight.current;
      setRestorationStatus("checking");
      const restoration = restoredShareFor(uppy)
        .then((restored) => {
          if (disposed) return;
          if (!restored) {
            uppy.clear();
            setRestorationStatus("discarded");
            syncFiles();
            return;
          }
          const { share, hasGhostFiles } = restored;
          if (share.status === "active") {
            setPublished(share);
            uppy.clear();
            setRestorationStatus("idle");
            notifySharePublished();
            syncFiles();
            return;
          }
          activeShareID.current = share.id;
          cancellationRequested.current = false;
          setPendingShareID(share.id);
          setBatchStarted(true);
          setRestorationStatus(hasGhostFiles ? "needs_files" : "resuming");
          syncFiles();
          if (!hasGhostFiles) {
            queueMicrotask(() => {
              if (!disposed && activeShareID.current === share.id) {
                uppy.emit("restore-confirmed");
              }
            });
          }
        })
        .catch(() => {
          if (disposed) return;
          setRestorationStatus("error");
        })
        .finally(() => {
          if (restorationInFlight.current === restoration) {
            restorationInFlight.current = null;
          }
        });
      restorationInFlight.current = restoration;
      return restoration;
    };

    const prepare = async (fileIDs: string[]) => {
      setPublished(null);
      setCopiedPublished(false);
      setPublishError(false);
      setCancelError(false);
      setCancelQueued(false);
      setRestrictionError("");
      setRestorationStatus("idle");
      setBatchStarted(true);
      setIsUploading(true);
      preparing.current = true;
      cancellationRequested.current = false;
      let cancellationAttempted = false;
      try {
        await prepareShareUpload(uppy, fileIDs, undefined, (shareID) => {
          activeShareID.current = shareID;
          setPendingShareID(shareID);
        });
        if (cancellationRequested.current) {
          cancellationAttempted = true;
          await cancelCurrentShare();
          throw new Error("upload batch canceled");
        }
      } catch (error) {
        if (
          cancellationRequested.current &&
          activeShareID.current &&
          !cancellationAttempted
        ) {
          await cancelCurrentShare();
        }
        if (!activeShareID.current) {
          setBatchStarted(false);
          setIsUploading(false);
        }
        throw error;
      } finally {
        preparing.current = false;
      }
    };

    const onComplete = (result: {
      successful?: readonly unknown[];
      failed?: readonly unknown[];
    }) => {
      const shareID = activeShareID.current;
      if (!shareID || cancellationRequested.current) return;
      void publishedShareFor(result, shareID)
        .then(async (share) => {
          if (
            activeShareID.current !== shareID ||
            cancellationRequested.current
          ) {
            return;
          }
          if (!share) {
            setIsUploading(false);
            return;
          }
          let finalShare = share;
          const desiredTitle = customTitleRef.current.trim();
          const preset = expirationPresetRef.current;
          const patch: { title?: string; expiresAt?: number | null } = {};
          if (desiredTitle) patch.title = desiredTitle;
          if (preset !== "7d") {
            patch.expiresAt = presetToTimestamp(preset);
          }
          if (Object.keys(patch).length > 0) {
            try {
              finalShare = await updateShare(share.id, patch);
            } catch {
              // Keep published share even if optional metadata update failed
            }
          }
          setPublished(finalShare);
          activeShareID.current = null;
          setPendingShareID(null);
          setBatchStarted(false);
          setIsUploading(false);
          setIsPaused(false);
          setRestorationStatus("idle");
          setCustomTitle("");
          setExpirationPreset("7d");
          uppy.clear();
          syncFiles();
          notifySharePublished();
        })
        .catch(() => {
          if (
            activeShareID.current === shareID &&
            !cancellationRequested.current
          ) {
            setIsUploading(false);
            setPublishError(true);
          }
        });
    };

    const requestCancellation = () => {
      cancellationRequested.current = true;
      if (preparing.current) {
        return;
      }
      void cancelCurrentShare();
    };

    const onRestored = () => void restoreCurrentBatch();
    const onRestoreConfirmed = () => {
      if (activeShareID.current) setRestorationStatus("resuming");
    };
    const onRestrictionFailed = (_file: unknown, error: Error) => {
      setRestrictionError(error.message);
    };

    retryCancellation.current = requestCancellation;
    retryRestoration.current = () => void restoreCurrentBatch();
    const detachCancellationHandlers = installBatchCancellationHandlers(
      uppy,
      () =>
        !cancellationRequested.current &&
        Boolean(activeShareID.current || preparing.current),
      requestCancellation,
    );

    uppy.addPreProcessor(prepare);
    uppy.on("complete", onComplete);
    uppy.on("restored", onRestored);
    uppy.on("restore-confirmed", onRestoreConfirmed);
    uppy.on("file-added", syncFiles);
    uppy.on("file-removed", syncFiles);
    uppy.on("progress", syncFiles);
    uppy.on("upload-progress", syncFiles);
    uppy.on("upload-success", syncFiles);
    uppy.on("upload-error", syncFiles);
    uppy.on("pause-all", syncFiles);
    uppy.on("resume-all", syncFiles);
    uppy.on("cancel-all", syncFiles);
    uppy.on("restriction-failed", onRestrictionFailed);

    if (uppy.getState().recoveredState) {
      void restoreCurrentBatch();
    } else {
      syncFiles();
    }

    return () => {
      disposed = true;
      restorationInFlight.current = null;
      uppy.removePreProcessor(prepare);
      uppy.off("complete", onComplete);
      uppy.off("restored", onRestored);
      uppy.off("restore-confirmed", onRestoreConfirmed);
      uppy.off("file-added", syncFiles);
      uppy.off("file-removed", syncFiles);
      uppy.off("progress", syncFiles);
      uppy.off("upload-progress", syncFiles);
      uppy.off("upload-success", syncFiles);
      uppy.off("upload-error", syncFiles);
      uppy.off("pause-all", syncFiles);
      uppy.off("resume-all", syncFiles);
      uppy.off("cancel-all", syncFiles);
      uppy.off("restriction-failed", onRestrictionFailed);
      detachCancellationHandlers();
      retryCancellation.current = () => undefined;
      retryRestoration.current = () => undefined;
    };
  }, [uppy]);

  const addSelectedFiles = (list: FileList | File[]) => {
    setRestrictionError("");
    setCancelQueued(false);
    setPublished(null);
    const items = Array.from(list);
    for (const file of items) {
      try {
        uppy.addFile({
          name: file.name,
          type: file.type || "application/octet-stream",
          data: file,
          source: "Local",
        });
      } catch (error: unknown) {
        if (error instanceof Error) {
          setRestrictionError(error.message);
        }
      }
    }
  };

  const confirmCancellation = () => {
    if (
      window.confirm(
        "Cancel this upload batch? Uploaded portions and completed files will be permanently removed.",
      )
    ) {
      uppy.cancelAll();
    }
  };

  const handleRemoveFile = (fileID: string) => {
    if (batchStarted) {
      confirmCancellation();
      return;
    }
    uppy.removeFile(fileID);
  };

  const handleStartUpload = () => {
    setRestrictionError("");
    if (restorationStatus === "needs_files") {
      uppy.emit("restore-confirmed");
    }
    void uppy.upload();
  };

  const handleTogglePause = () => {
    if (isPaused) {
      uppy.resumeAll();
    } else {
      uppy.pauseAll();
    }
  };

  const publishedURL = published?.publicPath
    ? new URL(published.publicPath, window.location.origin).href
    : "";

  const copyPublishedLink = async () => {
    if (!publishedURL) return;
    try {
      await navigator.clipboard.writeText(publishedURL);
      setCopiedPublished(true);
      window.setTimeout(() => setCopiedPublished(false), 2000);
    } catch {
      setCopiedPublished(false);
    }
  };

  const totalSizeBytes = files.reduce((sum, item) => sum + (item.size ?? 0), 0);
  const ghostCount = files.filter(
    (item) => item.isGhost && !item.progress.uploadComplete,
  ).length;
  const blocked = canceling || cancelError || restorationStatus === "checking";

  return (
    <section
      className="composer-card upload-area"
      aria-label="Upload files"
      onDragOver={(event) => {
        event.preventDefault();
        if (!blocked) setDragActive(true);
      }}
      onDragLeave={(event) => {
        if (event.currentTarget.contains(event.relatedTarget as Node | null)) {
          return;
        }
        setDragActive(false);
      }}
      onDrop={(event) => {
        event.preventDefault();
        setDragActive(false);
        if (!blocked && event.dataTransfer.files.length > 0) {
          addSelectedFiles(event.dataTransfer.files);
        }
      }}
    >
      <div className="composer-head">
        <h2>New share</h2>
        <p className="muted-copy">
          Up to {config.maxFilesPerDrop} files ·{" "}
          {formatBytes(config.maxDropSize)} max · resumable
        </p>
      </div>

      {blocked ? (
        <div className="upload-loading" role="status">
          {restorationStatus === "checking"
            ? "Checking an interrupted upload batch..."
            : canceling
              ? "Canceling this upload batch..."
              : "Resolve the previous batch cancellation before starting another upload."}
        </div>
      ) : restorationStatus === "error" ? (
        <div className="upload-restore-actions">
          <p role="alert">
            The interrupted batch could not be checked. Its browser data has
            been kept.
          </p>
          <div className="restore-btn-row">
            <button
              type="button"
              className="btn-secondary"
              onClick={() => retryRestoration.current()}
            >
              Retry restoration
            </button>
            <button
              type="button"
              className="btn-danger-outline"
              onClick={() => {
                uppy.clear();
                setRestorationStatus("discarded");
              }}
            >
              Discard browser data
            </button>
          </div>
        </div>
      ) : (
        <>
          <input
            ref={fileInputRef}
            type="file"
            multiple
            hidden
            aria-label="Select files to upload"
            onChange={(event) => {
              if (event.target.files && event.target.files.length > 0) {
                addSelectedFiles(event.target.files);
                event.target.value = "";
              }
            }}
          />

          <button
            type="button"
            className={`dropzone ${dragActive ? "is-dragover" : ""}`}
            onClick={() => fileInputRef.current?.click()}
            disabled={batchStarted && restorationStatus !== "needs_files"}
          >
            <span className="dropzone-icon" aria-hidden="true">
              ↑
            </span>
            <strong>
              {restorationStatus === "needs_files"
                ? "Reselect files to resume"
                : "Drop files here or browse"}
            </strong>
            <span>
              Max {formatBytes(config.maxFileSize)} per file · pauses &amp;
              resumes safely
            </span>
          </button>

          {files.length > 0 && (
            <div className="file-queue">
              <div className="file-queue-summary">
                <span>
                  {files.length} {files.length === 1 ? "file" : "files"}
                </span>
                <span>{formatBytes(totalSizeBytes)}</span>
              </div>
              <ul>
                {files.map((file) => (
                  <li key={file.id}>
                    <div className="queue-file-info">
                      <strong title={file.name}>{file.name}</strong>
                      <small>
                        {file.size != null ? formatBytes(file.size) : "—"}
                        {file.isGhost && !file.progress.uploadComplete
                          ? " · needs reselection"
                          : file.progress.uploadComplete
                            ? " · uploaded"
                            : file.progress.percentage
                              ? ` · ${file.progress.percentage}%`
                              : ""}
                      </small>
                    </div>
                    <button
                      type="button"
                      className="queue-remove-btn"
                      aria-label={`Remove ${file.name}`}
                      onClick={() => handleRemoveFile(file.id)}
                    >
                      ×
                    </button>
                  </li>
                ))}
              </ul>
            </div>
          )}

          {!batchStarted && (
            <div className="composer-options">
              <label className="field-group">
                <span>Title (optional)</span>
                <input
                  className="field-input"
                  placeholder="Defaults to Shared files"
                  maxLength={255}
                  value={customTitle}
                  onChange={(event) => setCustomTitle(event.target.value)}
                />
              </label>

              <div className="field-group">
                <span>Link expiration</span>
                <div
                  className="preset-pills"
                  role="group"
                  aria-label="Expiration preset"
                >
                  {(
                    [
                      ["24h", "24h"],
                      ["7d", "7 days"],
                      ["30d", "30 days"],
                      ["never", "Never"],
                    ] as const
                  ).map(([value, label]) => (
                    <button
                      key={value}
                      type="button"
                      className={expirationPreset === value ? "is-active" : ""}
                      aria-pressed={expirationPreset === value}
                      onClick={() => setExpirationPreset(value)}
                    >
                      {label}
                    </button>
                  ))}
                </div>
              </div>
            </div>
          )}

          {(isUploading || batchStarted) && (
            <div className="upload-progress-panel">
              <div className="progress-meta">
                <span>{isPaused ? "Paused" : "Uploading chunks..."}</span>
                <span>{totalProgress}%</span>
              </div>
              <div
                className="progress-track"
                role="progressbar"
                aria-valuenow={totalProgress}
                aria-valuemin={0}
                aria-valuemax={100}
              >
                <div
                  className="progress-fill"
                  style={{ width: `${totalProgress}%` }}
                />
              </div>
              <div className="progress-actions">
                <button
                  type="button"
                  className="btn-secondary"
                  onClick={handleTogglePause}
                >
                  {isPaused ? "Resume" : "Pause"}
                </button>
              </div>
            </div>
          )}

          {!batchStarted && (
            <button
              type="button"
              className="btn-primary btn-full"
              disabled={files.length === 0}
              onClick={handleStartUpload}
            >
              {files.length === 0
                ? "Select files to upload"
                : `Upload ${files.length} ${files.length === 1 ? "file" : "files"} & get link`}
            </button>
          )}

          {batchStarted &&
            restorationStatus === "needs_files" &&
            ghostCount === 0 && (
              <button
                type="button"
                className="btn-primary btn-full"
                onClick={handleStartUpload}
              >
                Resume upload
              </button>
            )}
        </>
      )}

      {restrictionError && (
        <p className="inline-alert" role="alert">
          {restrictionError}
        </p>
      )}

      {restorationStatus === "needs_files" && (
        <p className="upload-restore-status" role="status">
          This interrupted batch is valid, but some local files could not be
          recovered. Reselect the requested files to resume from their saved
          offsets.
        </p>
      )}
      {restorationStatus === "resuming" && (
        <p className="upload-restore-status" role="status">
          Interrupted batch restored. Uploading from the last saved offsets.
        </p>
      )}
      {restorationStatus === "discarded" && (
        <p className="upload-restore-status" role="status">
          Stale browser upload data was discarded because it no longer matched a
          private share.
        </p>
      )}

      {pendingShareID && (
        <div className="upload-cancel-actions">
          <button
            type="button"
            className="btn-danger-outline"
            disabled={canceling}
            onClick={confirmCancellation}
          >
            {canceling ? "Canceling..." : "Cancel upload batch"}
          </button>
          {cancelError && (
            <>
              <p role="alert">Cancellation could not be confirmed.</p>
              <button
                type="button"
                className="btn-secondary"
                disabled={canceling}
                onClick={() => retryCancellation.current()}
              >
                Retry cancellation
              </button>
            </>
          )}
        </div>
      )}

      {cancelQueued && (
        <p className="upload-cancel-status" role="status">
          Batch cancellation queued. Uploaded data is being removed.
        </p>
      )}

      {published?.publicPath && (
        <div className="upload-complete-card" role="status">
          <strong>Share ready</strong>
          <div className="copy-field">
            <input
              aria-label="Ready share link"
              readOnly
              value={publishedURL}
            />
            <button
              type="button"
              className="btn-primary"
              onClick={copyPublishedLink}
            >
              {copiedPublished ? "Copied" : "Copy"}
            </button>
          </div>
          <div className="complete-links">
            <a href={published.publicPath}>Open public share</a>
            <NavLink to={`/shares/${encodeURIComponent(published.id)}`}>
              Manage share
            </NavLink>
          </div>
        </div>
      )}

      {publishError && (
        <p className="inline-alert" role="alert">
          Upload completed, but the share link could not be loaded. Refresh to
          check its status.
        </p>
      )}
    </section>
  );
}

function presetToTimestamp(
  preset: Exclude<ExpirationPreset, "7d">,
): number | null {
  if (preset === "never") return null;
  const nowSec = Math.floor(Date.now() / 1000);
  if (preset === "24h") return nowSec + 24 * 60 * 60;
  return nowSec + 30 * 24 * 60 * 60;
}
