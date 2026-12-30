import { useCallback, useState } from "react";

import { isApiError } from "@/core/api";

import {
  captureImageFromCamera,
  pickImagesFromLibrary,
  type PickedImage,
} from "./image-utils";
import { type PendingImage } from "../composer/session-composer";
import { useUploadAttachment } from "../hooks/use-session";

function errorText(error: unknown, fallback: string): string {
  return isApiError(error) ? error.message : fallback;
}

export function useImageUploads(
  sessionId: string,
  setActionError: (value: string | null) => void,
) {
  const [pendingImages, setPendingImages] = useState<PendingImage[]>([]);
  const uploadAttachment = useUploadAttachment(sessionId);
  const uploadPickedImages = useCallback(
    async (picked: PickedImage[]) => {
      if (picked.length === 0) return;
      const entries = picked.map((img, i) => ({
        localId: `${Date.now()}-${i}-${Math.random().toString(36).slice(2, 7)}`,
        img,
      }));
      setPendingImages((prev) => [
        ...prev,
        ...entries.map((e) => ({
          localId: e.localId,
          localUri: e.img.uri,
          uploading: true,
        })),
      ]);
      for (const entry of entries) {
        try {
          const uploaded = await uploadAttachment.mutateAsync({
            uri: entry.img.uri,
            name: entry.img.name,
            type: entry.img.type,
          });
          setPendingImages((prev) =>
            prev.map((item) =>
              item.localId === entry.localId
                ? { ...item, attachment: uploaded, uploading: false }
                : item,
            ),
          );
        } catch (err) {
          const msg = errorText(err, "Couldn't upload image.");
          setActionError(msg);
          setPendingImages((prev) =>
            prev.map((item) =>
              item.localId === entry.localId
                ? { ...item, uploading: false, error: msg }
                : item,
            ),
          );
        }
      }
    },
    [uploadAttachment, setActionError],
  );

  const handlePickPhotos = useCallback(() => {
    const remaining = Math.max(0, 4 - pendingImages.length);
    if (remaining === 0) return;
    setActionError(null);
    void pickImagesFromLibrary(remaining)
      .then((picked) => uploadPickedImages(picked))
      .catch((err) =>
        setActionError(
          err instanceof Error ? err.message : "Couldn't open photo library.",
        ),
      );
  }, [pendingImages.length, uploadPickedImages, setActionError]);

  const handleTakePhoto = useCallback(() => {
    if (pendingImages.length >= 4) return;
    setActionError(null);
    void captureImageFromCamera()
      .then((picked) => (picked ? uploadPickedImages([picked]) : undefined))
      .catch((err) =>
        setActionError(
          err instanceof Error ? err.message : "Couldn't open camera.",
        ),
      );
  }, [pendingImages.length, uploadPickedImages, setActionError]);

  return { pendingImages, setPendingImages, handleTakePhoto, handlePickPhotos };
}
