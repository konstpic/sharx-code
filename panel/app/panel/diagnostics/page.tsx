import { RequirePerm } from "@/components/panel/RequirePerm";
import { DiagnosticsPage } from "@/components/diagnostics/DiagnosticsPage";

export default function Page() {
  return (
    <RequirePerm perm="dashboard:read">
      <DiagnosticsPage />
    </RequirePerm>
  );
}
