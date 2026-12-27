/**
 * One CSV cell, safe to open in a spreadsheet. These exports carry text typed
 * by strangers (names, schools, free-form answers). A leading = + - @, even
 * after whitespace, or a leading tab, CR or LF, can make Excel and Sheets
 * evaluate the cell as a formula; a leading apostrophe keeps it text. Quotes
 * are doubled, and any cell holding a quote, comma or line break is wrapped.
 */
export const csvCell = (value: unknown): string => {
  let text = value == null ? "" : String(value);
  if (/^\s*[=+\-@]|^[\t\r\n]/.test(text)) text = `'${text}`;
  return /[",\r\n]/.test(text) ? `"${text.replace(/"/g, '""')}"` : text;
};

/**
 * The filled cells under the column headed `name`, in any case, trimmed; null
 * when no column is headed that.
 */
export const csvColumn = (text: string, name: string): string[] | null => {
  const [header = [], ...rows] = parseCsv(text);
  const column = header.findIndex(
    (h) => h.trim().toLowerCase() === name.toLowerCase(),
  );
  if (column < 0) return null;
  return rows.map((row) => row[column]?.trim() ?? "").filter(Boolean);
};

/**
 * The rows of a CSV file, as Excel and Sheets save it: a quoted cell may hold
 * commas, line breaks and doubled quotes, lines end in LF or CRLF, and a
 * leading byte-order mark is dropped.
 */
export const parseCsv = (text: string): string[][] => {
  const rows: string[][] = [];
  let row: string[] = [];
  let cell = "";
  let quoted = false;
  const s = text.replace(/^\uFEFF/, "");
  for (let i = 0; i < s.length; i++) {
    const c = s[i];
    if (quoted) {
      if (c === '"' && s[i + 1] === '"') {
        cell += '"';
        i++;
      } else if (c === '"') quoted = false;
      else cell += c;
    } else if (c === '"') quoted = true;
    else if (c === ",") {
      row.push(cell);
      cell = "";
    } else if (c === "\n" || c === "\r") {
      if (c === "\r" && s[i + 1] === "\n") i++;
      row.push(cell);
      rows.push(row);
      row = [];
      cell = "";
    } else cell += c;
  }
  if (cell || row.length > 0) {
    row.push(cell);
    rows.push(row);
  }
  return rows;
};
