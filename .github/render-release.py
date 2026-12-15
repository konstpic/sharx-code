"""Render the same download instructions for both GitHub repositories."""
import os
from pathlib import Path


def render(notes, version, hub, harbor, host, project):
    registries = []
    if hub:
        registries.append(("Docker Hub", "docker.io/konstpic"))
    if harbor:
        registries.append(("Harbor", f"{host}/{project}"))
    if not registries:
        raise ValueError("No registry published the release")

    channel = "latest"
    if version.endswith(("-beta", "-dev")):
        channel += "-" + version.rsplit("-", 1)[1]
    primary = registries[0][1]
    replacements = {"HARBOR_HOST": host, "HARBOR_PROJECT": project}
    for image in ("sharx", "sharxnode", "sharxbalancer"):
        replacements[image.upper() + "_TAG_VERSION"] = f"{primary}/{image}:{version}"
        replacements[image.upper() + "_TAG_LATEST"] = f"{primary}/{image}:{channel}"
    for key, value in replacements.items():
        notes = notes.replace("{{" + key + "}}", value)

    lines = [notes.rstrip(), "", "### Docker images (linux/amd64)", ""]
    for title, prefix in registries:
        lines.extend([f"**{title}**", "", "```sh"])
        for image in ("sharx", "sharxnode", "sharxbalancer"):
            lines.append(f"docker pull {prefix}/{image}:{version}")
        lines.extend(["```", ""])
    lines.append(f"Watchtower channel tag `:{channel}` · PostgreSQL `postgres:16-alpine`")
    return "\n".join(lines) + "\n"


if __name__ == "__main__":
    env = os.environ
    source = Path("release-notes", env["RELEASE_TAG"] + ".md")
    result = render(source.read_text(), env["VERSION"], env["ON_HUB"] == "true",
                    env["ON_HARBOR"] == "true", env["HARBOR_HOST"], env["HARBOR_PROJECT"])
    Path(env["RUNNER_TEMP"], "release-notes.md").write_text(result)
