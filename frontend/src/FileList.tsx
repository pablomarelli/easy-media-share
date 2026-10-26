import { lazy, Suspense, useId, useState } from "react";
import { formatBytes } from "./formatBytes";

const PdfPreview = lazy(() => import("./PdfPreview"));

type SharedFile = {
  id: string;
  name: string;
  contentType: string;
  sizeBytes: number;
};

export function FileList({
  files,
  fileURL,
}: {
  files: SharedFile[];
  fileURL?: (fileID: string) => string;
}) {
  return (
    <ul className="shared-file-list">
      {files.map((file) => (
        <FileItem
          key={`${file.id}:${fileURL?.(file.id)}`}
          file={file}
          url={fileURL?.(file.id)}
        />
      ))}
    </ul>
  );
}

function previewKind(contentType: string) {
  switch (contentType.toLowerCase().split(";")[0].trim()) {
    case "image/jpeg":
    case "image/png":
    case "image/gif":
    case "image/webp":
    case "image/bmp":
      return "image";
    case "video/mp4":
    case "video/webm":
    case "video/ogg":
      return "video";
    case "audio/mpeg":
    case "audio/mp4":
    case "audio/ogg":
    case "audio/wav":
    case "audio/wave":
    case "audio/x-wav":
    case "audio/aiff":
      return "audio";
    case "application/pdf":
      return "pdf";
    default:
      return null;
  }
}

function FileItem({ file, url }: { file: SharedFile; url?: string }) {
  const previewID = useId();
  const [open, setOpen] = useState(false);
  const [status, setStatus] = useState<"loading" | "ready" | "error">(
    "loading",
  );
  const kind = previewKind(file.contentType);
  const previewURL = `${url}?preview=1`;
  const ready = () => setStatus("ready");
  const failed = () => setStatus("error");

  return (
    <li>
      <div className="shared-file-row">
        <div className="shared-file-info">
          {url ? (
            <a href={url} aria-label={file.name}>
              <strong>{file.name}</strong>
              <span className="file-download-label">Download</span>
            </a>
          ) : (
            <strong>{file.name}</strong>
          )}
          <p>
            {file.contentType} · {formatBytes(file.sizeBytes)}
          </p>
        </div>
        {url && kind && (
          <button
            className="file-preview-toggle"
            type="button"
            aria-label={`${open ? "Hide preview of" : "Preview"} ${file.name}`}
            aria-expanded={open}
            aria-controls={open ? previewID : undefined}
            onClick={() => {
              setOpen(!open);
              setStatus("loading");
            }}
          >
            {open ? "Hide preview" : "Preview"}
          </button>
        )}
      </div>
      {url && !kind && (
        <p className="file-preview-note">
          Preview unavailable for this format. Download to open it.
        </p>
      )}
      {open && (
        <div
          id={previewID}
          className="file-preview"
          role="region"
          aria-label={`Preview of ${file.name}`}
        >
          {status === "error" ? (
            <p role="alert">
              This preview could not be loaded. Try again or download the file
              to open it.
            </p>
          ) : (
            <>
              {status === "loading" && kind !== "pdf" && (
                <p role="status">Loading preview...</p>
              )}
              {kind === "image" && (
                <img
                  src={previewURL}
                  alt={file.name}
                  onLoad={ready}
                  onError={failed}
                />
              )}
              {kind === "video" && (
                <video
                  src={previewURL}
                  aria-label={file.name}
                  controls
                  preload="metadata"
                  playsInline
                  onLoadedMetadata={ready}
                  onError={failed}
                />
              )}
              {kind === "audio" && (
                <audio
                  src={previewURL}
                  aria-label={file.name}
                  controls
                  preload="metadata"
                  onLoadedMetadata={ready}
                  onError={failed}
                />
              )}
              {kind === "pdf" && (
                <>
                  <Suspense
                    fallback={<p role="status">Loading PDF viewer...</p>}
                  >
                    <PdfPreview url={previewURL} name={file.name} />
                  </Suspense>
                </>
              )}
            </>
          )}
        </div>
      )}
    </li>
  );
}
