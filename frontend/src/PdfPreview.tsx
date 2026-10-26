import { useEffect, useRef, useState } from "react";
import {
  getDocument,
  GlobalWorkerOptions,
  type PDFDocumentProxy,
  type RenderTask,
} from "pdfjs-dist";
import workerURL from "pdfjs-dist/build/pdf.worker.min.mjs?url";

GlobalWorkerOptions.workerSrc = workerURL;

export default function PdfPreview({
  url,
  name,
}: {
  url: string;
  name: string;
}) {
  const canvas = useRef<HTMLCanvasElement>(null);
  const [document, setDocument] = useState<PDFDocumentProxy | null>(null);
  const [pageNumber, setPageNumber] = useState(1);
  const [busy, setBusy] = useState(true);
  const [error, setError] = useState(false);

  useEffect(() => {
    let active = true;
    const task = getDocument({
      url,
      withCredentials: true,
      enableXfa: false,
      maxImageSize: 16_000_000,
      disableAutoFetch: true,
      disableStream: true,
    });
    task.promise
      .then((pdf) => {
        if (active) setDocument(pdf);
      })
      .catch(() => {
        if (active) setError(true);
      });
    return () => {
      active = false;
      void task.destroy();
    };
  }, [url]);

  useEffect(() => {
    if (!document) return;
    let active = true;
    let rendering: RenderTask | undefined;
    setBusy(true);
    document
      .getPage(pageNumber)
      .then(async (page) => {
        if (!active || !canvas.current) return;
        const viewport = page.getViewport({ scale: 1 });
        const scale = Math.min(
          1.5,
          4096 / Math.max(viewport.width, viewport.height),
        );
        const scaled = page.getViewport({ scale });
        canvas.current.width = Math.ceil(scaled.width);
        canvas.current.height = Math.ceil(scaled.height);
        rendering = page.render({ canvas: canvas.current, viewport: scaled });
        await rendering.promise;
        if (active) setBusy(false);
      })
      .catch(() => {
        if (active) setError(true);
      });
    return () => {
      active = false;
      rendering?.cancel();
    };
  }, [document, pageNumber]);

  if (error)
    return (
      <p role="alert">
        This PDF could not be previewed. Download it to open it in your PDF
        reader.
      </p>
    );
  return (
    <div className="pdf-preview">
      {busy && <p role="status">Loading PDF preview...</p>}
      <canvas
        ref={canvas}
        role="img"
        aria-label={`${name}, page ${pageNumber}`}
      />
      {document && (
        <div className="pdf-preview-controls">
          <button
            type="button"
            disabled={busy || pageNumber === 1}
            onClick={() => setPageNumber(pageNumber - 1)}
          >
            Previous page
          </button>
          <span aria-live="polite">
            Page {pageNumber} of {document.numPages}
          </span>
          <button
            type="button"
            disabled={busy || pageNumber === document.numPages}
            onClick={() => setPageNumber(pageNumber + 1)}
          >
            Next page
          </button>
        </div>
      )}
      <p className="file-preview-note">
        Download the PDF for searchable text and your reader’s accessibility
        tools.
      </p>
    </div>
  );
}
