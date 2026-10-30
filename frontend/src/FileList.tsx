import { useId, useState } from "react";
import { formatBytes } from "./formatBytes";
import { FilePreview, previewKind, type SharedFile } from "./FilePreview";

export function FileList({
  files,
  fileURL,
  onPreview,
}: {
  files: SharedFile[];
  fileURL?: (fileID: string) => string;
  onPreview?: (fileID: string) => void;
}) {
  return (
    <ul className="shared-file-list">
      {files.map((file) => (
        <FileItem
          key={`${file.id}:${fileURL?.(file.id)}`}
          file={file}
          url={fileURL?.(file.id)}
          onPreview={onPreview}
        />
      ))}
    </ul>
  );
}

function FileItem({
  file,
  url,
  onPreview,
}: {
  file: SharedFile;
  url?: string;
  onPreview?: (fileID: string) => void;
}) {
  const previewID = useId();
  const [open, setOpen] = useState(false);
  const kind = previewKind(file.contentType);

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
            aria-expanded={onPreview ? undefined : open}
            aria-controls={open ? previewID : undefined}
            onClick={() => {
              if (onPreview) onPreview(file.id);
              else setOpen(!open);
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
      {open && url && (
        <div
          id={previewID}
          className="file-preview"
          role="region"
          aria-label={`Preview of ${file.name}`}
        >
          <FilePreview file={file} url={url} />
        </div>
      )}
    </li>
  );
}
