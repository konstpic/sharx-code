import { RequirePerm } from "@/components/panel/RequirePerm";
import { DashboardHome } from "@/components/monitor/DashboardHome";

export default function Page() {
  return (
    <RequirePerm perm="dashboard:read" redirectToLanding>
      <DashboardHome />
    </RequirePerm>
  );
}
