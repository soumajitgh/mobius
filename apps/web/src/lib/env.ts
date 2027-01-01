import { z } from "zod";

const envSchema = z.object({
  MOBIUS_WEB_API_BASE_URL: z.string().default(""),
});

export const env = envSchema.parse({
  MOBIUS_WEB_API_BASE_URL: import.meta.env.MOBIUS_WEB_API_BASE_URL ?? "",
});
