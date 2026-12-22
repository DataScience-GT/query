import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { SemesterService } from "@query/contract/gen/query/v1/semester_pb";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { prefetch } from "@/lib/rpc/server";
import AdminBootcampPage from "./AdminBootcampPage";

export const metadata = { title: "Bootcamp" };

export default async function Page({
  searchParams,
}: {
  searchParams: Promise<{ [key: string]: string | string[] | undefined }>;
}) {
  const raw = (await searchParams).term;
  const term = typeof raw === "string" ? raw : undefined;
  return (
    <PrefetchedPage
      // Awaited, not streamed: the page renders a loading state while a read is
      // pending, so a read that lands mid-stream fails hydration.
      reads={async () => {
        await Promise.all([
          prefetch(BootcampService.method.attendance, { term }),
          prefetch(BootcampService.method.adminWorkshops, { term }),
          prefetch(SemesterService.method.get, {}),
        ]);
      }}
    >
      {/* Keyed, so a link to another term, or to none, starts the page over. */}
      <AdminBootcampPage key={term} initialTerm={term} />
    </PrefetchedPage>
  );
}
