import { lazy, Suspense, useState } from "react";

const PdfPreview = lazy(() => import("./PdfPreview"));

export type SharedFile = {
  id: string;
  name: string;
  contentType: string;
  sizeBytes: number;
};

export function previewKind(contentType: string) {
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

export function FilePreview({ file, url }: { file: SharedFile; url: string }) {
  const [status, setStatus] = useState<"loading" | "ready" | "error">(
    "loading",
  );
  const kind = previewKind(file.contentType);
  const ready = () => setStatus("ready");
  const failed = () => setStatus("error");
  const previewURL = `${url}?preview=1`;

  if (!kind)
    return (
      <p className="file-preview-note">
        Preview unavailable for this format. Download to open it.
      </p>
    );
  if (status === "error")
    return (
      <div>
        <p role="alert">
          This preview could not be loaded. Try again or download the file to
          open it.
        </p>
        <button
          className="file-preview-toggle"
          type="button"
          onClick={() => setStatus("loading")}
        >
          Retry preview
        </button>
      </div>
    );
  return (
    <>
      {status === "loading" && kind !== "pdf" && (
        <p role="status">Loading preview...</p>
      )}
      {kind === "image" && (
        <img src={previewURL} alt={file.name} onLoad={ready} onError={failed} />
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
        <Suspense fallback={<p role="status">Loading PDF viewer...</p>}>
          <PdfPreview url={previewURL} name={file.name} />
        </Suspense>
      )}
    </>
  );
}
