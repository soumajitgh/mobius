import { ImageManipulator, SaveFormat } from "expo-image-manipulator";
import * as ImagePicker from "expo-image-picker";

import type { AttachmentUploadFile } from "@/core/api";

const MAX_IMAGE_DIMENSION = 1920;
const JPEG_QUALITY = 0.82;

export type PickedImage = AttachmentUploadFile & {
  width: number;
  height: number;
};

function inferMimeType(asset: ImagePicker.ImagePickerAsset): string {
  const mime = asset.mimeType?.toLowerCase();
  if (
    mime === "image/png" ||
    mime === "image/jpeg" ||
    mime === "image/webp" ||
    mime === "image/gif"
  ) {
    return mime;
  }
  const lower = (asset.fileName ?? asset.uri).toLowerCase();
  if (lower.endsWith(".png")) return "image/png";
  if (lower.endsWith(".webp")) return "image/webp";
  if (lower.endsWith(".gif")) return "image/gif";
  return "image/jpeg";
}

function defaultFileName(mime: string, raw?: string | null): string {
  if (raw && raw.trim()) return raw.trim();
  const ext =
    mime === "image/png"
      ? "png"
      : mime === "image/webp"
        ? "webp"
        : mime === "image/gif"
          ? "gif"
          : "jpg";
  return `image-${Date.now()}.${ext}`;
}

/**
 * Resizes oversized photos and normalizes non-standard mobile formats (such as
 * HEIC) to JPEG before uploading to the session sandbox.
 */
async function prepareImageForUpload(
  asset: ImagePicker.ImagePickerAsset,
): Promise<PickedImage> {
  const originalMime = asset.mimeType?.toLowerCase() ?? "";
  const isSupportedDirect =
    originalMime === "image/png" ||
    originalMime === "image/jpeg" ||
    originalMime === "image/webp" ||
    originalMime === "image/gif";
  const tooLarge =
    asset.width > MAX_IMAGE_DIMENSION || asset.height > MAX_IMAGE_DIMENSION;

  if (isSupportedDirect && !tooLarge) {
    const type = inferMimeType(asset);
    return {
      uri: asset.uri,
      name: defaultFileName(type, asset.fileName),
      type,
      width: asset.width,
      height: asset.height,
    };
  }

  try {
    const ctx = ImageManipulator.manipulate(asset.uri);
    if (tooLarge) {
      if (asset.width >= asset.height) {
        ctx.resize({ width: MAX_IMAGE_DIMENSION });
      } else {
        ctx.resize({ height: MAX_IMAGE_DIMENSION });
      }
    }
    const imageRef = await ctx.renderAsync();
    const keepPng = originalMime === "image/png";
    const result = await imageRef.saveAsync({
      compress: keepPng ? 1 : JPEG_QUALITY,
      format: keepPng ? SaveFormat.PNG : SaveFormat.JPEG,
    });
    imageRef.release();
    ctx.release();
    const type = keepPng ? "image/png" : "image/jpeg";
    const baseName = (asset.fileName ?? `image-${Date.now()}`).replace(
      /\.[^.]+$/,
      "",
    );
    return {
      uri: result.uri,
      name: `${baseName}.${keepPng ? "png" : "jpg"}`,
      type,
      width: result.width,
      height: result.height,
    };
  } catch {
    const type = inferMimeType(asset);
    return {
      uri: asset.uri,
      name: defaultFileName(type, asset.fileName),
      type,
      width: asset.width,
      height: asset.height,
    };
  }
}

export async function pickImagesFromLibrary(
  remainingSlots: number,
): Promise<PickedImage[]> {
  if (remainingSlots <= 0) return [];
  const perm = await ImagePicker.requestMediaLibraryPermissionsAsync();
  if (!perm.granted) {
    throw new Error("Photo library permission is required to attach images.");
  }
  const res = await ImagePicker.launchImageLibraryAsync({
    mediaTypes: ["images"],
    allowsMultipleSelection: remainingSlots > 1,
    selectionLimit: remainingSlots,
    quality: 0.9,
  });
  if (res.canceled || !res.assets?.length) {
    return [];
  }
  const picked = res.assets.slice(0, remainingSlots);
  return Promise.all(picked.map(prepareImageForUpload));
}

export async function captureImageFromCamera(): Promise<PickedImage | null> {
  const perm = await ImagePicker.requestCameraPermissionsAsync();
  if (!perm.granted) {
    throw new Error("Camera permission is required to take a photo.");
  }
  const res = await ImagePicker.launchCameraAsync({
    mediaTypes: ["images"],
    quality: 0.9,
  });
  if (res.canceled || !res.assets?.[0]) {
    return null;
  }
  return prepareImageForUpload(res.assets[0]);
}
