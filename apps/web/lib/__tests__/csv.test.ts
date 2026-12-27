import { csvCell, csvColumn, parseCsv } from "@/lib/csv";
import { describe, expect, it } from "vitest";

describe("csvCell", () => {
  it.each([
    "=SUM(A1)",
    "+1",
    "-1",
    "@cmd",
    "\tx",
    "\rx",
    "\nx",
    "\n=1+1",
    " =1+1",
  ])("keeps %j from being read as a formula", (value) => {
    expect(csvCell(value).replace(/^"/, "").startsWith("'")).toBe(true);
  });

  it("doubles quotes and wraps cells with commas or line breaks", () => {
    expect(csvCell('say "hi", ok')).toBe('"say ""hi"", ok"');
    expect(csvCell("a\nb")).toBe('"a\nb"');
  });

  it("guards a formula that also needs quoting", () => {
    expect(csvCell('=HYPERLINK("x","y")')).toBe(`"'=HYPERLINK(""x"",""y"")"`);
  });

  it("writes null and undefined as empty and leaves plain text alone", () => {
    expect(csvCell(null)).toBe("");
    expect(csvCell(undefined)).toBe("");
    expect(csvCell("Ada Lovelace")).toBe("Ada Lovelace");
    expect(csvCell(42)).toBe("42");
  });
});

describe("parseCsv", () => {
  it("reads back what csvCell writes", () => {
    const cells = ['say "hi", ok', "a\nb", "Ada", ""];
    const text = [cells.map(csvCell).join(","), "x,y"].join("\n");
    expect(parseCsv(text)).toEqual([cells, ["x", "y"]]);
  });

  it("takes CRLF lines, a byte-order mark and a trailing line break", () => {
    expect(parseCsv("\uFEFFName,Id\r\nAda,1\r\n")).toEqual([
      ["Name", "Id"],
      ["Ada", "1"],
    ]);
  });

  it("is empty for an empty file", () => {
    expect(parseCsv("")).toEqual([]);
  });
});

describe("csvColumn", () => {
  it("reads one column by its heading in any case, past quoted cells", () => {
    const text =
      '\uFEFFName,EMAIL ,Why\r\n"Lovelace, Ada", ada@example.com ,"one\ntwo, three"\r\nNo address,,x\r\nBo,"bo@example.com",y\r\n';
    expect(csvColumn(text, "email")).toEqual([
      "ada@example.com",
      "bo@example.com",
    ]);
  });

  it("is null without that column", () => {
    expect(csvColumn("Name,Id\nAda,1", "Email")).toBeNull();
    expect(csvColumn("", "Email")).toBeNull();
  });
});
