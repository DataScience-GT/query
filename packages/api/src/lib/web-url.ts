import { z } from "zod";

// `new URL()` and `.url()` accept javascript:, data:, mailto: and file:, which
// become a clickable link in an email or on a page. Anything that ends up as a
// link allows http and https only.
export const isWebUrl = (value: string): boolean => {
  try {
    const protocol = new URL(value).protocol;
    return protocol === "http:" || protocol === "https:";
  } catch {
    return false;
  }
};

/** A string that parses as a URL and uses http or https. Chain `.max()` etc. */
export const webUrl = (message: string) =>
  z.string().url().refine(isWebUrl, message);
