import { defineCollection } from "astro:content";
import { z } from "astro/zod";
import { guidesLoader } from "./guides";

const guides = defineCollection({
  loader: guidesLoader(),
  schema: z.object({
    order: z.number(),
    title: z.string(),
    description: z.string(),
    file: z.string(),
  }),
});

export const collections = { guides };
