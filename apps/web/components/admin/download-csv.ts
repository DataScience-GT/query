import { downloadBlob } from "@/components/admin/download-blob";
import { csvCell } from "@/lib/csv";

/** Saves `rows` as a CSV file. Every cell goes through csvCell, the formula guard. */
export function downloadCsv(fileName: string, rows: unknown[][]) {
  const csv = rows.map((row) => row.map(csvCell).join(",")).join("\n");
  downloadBlob(
    new Blob([csv], { type: "text/csv;charset=utf-8;" }),
    fileName,
  );
}
