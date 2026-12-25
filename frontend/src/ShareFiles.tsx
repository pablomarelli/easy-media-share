import { useRef, useState, type ReactNode } from "react";
import { FileList } from "./FileList";
import { FilePreview, previewKind, type SharedFile } from "./FilePreview";

// Keep the gallery selection and the list's Preview actions in one place, while
// letting the owner's link and management controls sit between the two views.
export function ShareFiles({
  files,
  fileURL,
  completedFiles,
  children,
}: {
  files: SharedFile[];
  fileURL?: (fileID: string) => string;
  completedFiles?: number;
  children?: ReactNode;
}) {
  const [selectedID, setSelectedID] = useState<string | undefined>();
  const gallery = useRef<HTMLElement>(null);
  const firstPreview = Math.max(
    0,
    files.findIndex((file) => previewKind(file.contentType)),
  );
  const selectedIndex = files.findIndex((file) => file.id === selectedID);
  const index = selectedIndex === -1 ? firstPreview : selectedIndex;
  const selected = files[index];
  const selectFromList = (fileID: string) => {
    setSelectedID(fileID);
    gallery.current?.focus({ preventScroll: true });
    gallery.current?.scrollIntoView({ block: "start" });
  };

  return (
    <>
      {fileURL && selected && (
        <section
          ref={gallery}
          className="share-gallery"
          aria-label="File preview"
          tabIndex={-1}
          onKeyDown={(event) => {
            if (event.key === "ArrowLeft" && index > 0) {
              event.preventDefault();
              setSelectedID(files[index - 1].id);
            } else if (event.key === "ArrowRight" && index < files.length - 1) {
              event.preventDefault();
              setSelectedID(files[index + 1].id);
            }
          }}
        >
          <div className="share-gallery-heading">
            <strong>{selected.name}</strong>
            <span aria-live="polite">
              File {index + 1} of {files.length}
            </span>
          </div>
          <div className="file-preview share-gallery-stage">
            <FilePreview
              key={fileURL(selected.id)}
              file={selected}
              url={fileURL(selected.id)}
            />
          </div>
          <div className="share-gallery-controls">
            <button
              type="button"
              disabled={index === 0}
              onClick={() => setSelectedID(files[index - 1].id)}
            >
              Previous file
            </button>
            <a
              href={fileURL(selected.id)}
              aria-label={`Download ${selected.name}`}
            >
              Download file
            </a>
            <button
              type="button"
              disabled={index === files.length - 1}
              onClick={() => setSelectedID(files[index + 1].id)}
            >
              Next file
            </button>
          </div>
        </section>
      )}
      {children}
      <div
        className={
          completedFiles === undefined
            ? "public-share-files"
            : "share-detail-files"
        }
      >
        {completedFiles !== undefined && (
          <>
            <h2>Files</h2>
            <p>
              {completedFiles}/{files.length} uploaded
            </p>
          </>
        )}
        <FileList
          files={files}
          fileURL={fileURL}
          onPreview={fileURL ? selectFromList : undefined}
        />
      </div>
    </>
  );
}
