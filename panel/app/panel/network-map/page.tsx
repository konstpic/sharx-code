import { RequirePerm } from "@/components/panel/RequirePerm";
import { NetworkMap } from "@/components/network-map/NetworkMap";

export default function Page() {
  return (
    <RequirePerm perm="inbounds:read|nodes:read">
      <NetworkMap />
    </RequirePerm>
  );
}
