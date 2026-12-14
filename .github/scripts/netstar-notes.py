import os
import re
import subprocess
import sys


def git(*args):
    return subprocess.check_output(["git", *args], encoding="utf-8", errors="replace")


def previous_release(revision, upstream, published):
    tags = {}
    refs = git("for-each-ref", "--sort=version:refname",
               "--format=%(refname:strip=2) %(objectname) %(*objectname)", "refs/tags/v*")
    for line in refs.splitlines():
        tag, target, peeled = line.split(" ")
        if tag in published and re.fullmatch(r"v\d+\.\d+\.\d+(-netstar\.[1-9]\d*)?", tag):
            tags[peeled or target] = tag
    history = git("rev-list", "--first-parent", revision, "^" + upstream).splitlines()
    return next((tags[sha] for sha in history[1:] if sha in tags), None)


def changes(site, revision, exclude, local):
    log = git("log", "--first-parent", "-n", "50", "--format=%H%x00%s%x00%b",
              "-z", revision, *exclude).removesuffix("\0").split("\0")
    items = []
    for sha, subject, body in zip(log[::3], log[1::3], log[2::3]):
        merge = re.match(r"Merge pull request #(\d+) ", subject)
        squash = re.search(r" \(#(\d+)\)$", subject)
        if merge:
            subject = body.strip().partition("\n")[0]
        elif squash:
            subject = subject[:squash.start()]
        title = re.sub(r"^\[[^]]+\]\s*", "", subject).strip()
        if not title or title.startswith("Merge "):
            continue
        if local and not git("diff", "--name-only", sha + "^", sha, "--", ".",
                             ":(exclude).github", ":(exclude)README*.md", ":(exclude)NETSTAR-NOTICE.md"):
            continue
        if merge or squash:
            number = (merge or squash).group(1)
            link = f"[#{number}]({site}/pull/{number})"
        else:
            link = f"[{sha[:8]}]({site}/commit/{sha})"
        text = " ".join(title.split()).replace("`", "'").replace("<", "‹")[:180]
        items.append(f"- `{text}` {link}")
        if len(items) == 8:
            break
    return items


def render(tag, revision, upstream, published):
    site = os.environ["GITHUB_SERVER_URL"] + "/" + os.environ["GITHUB_REPOSITORY"]
    official = os.environ["GITHUB_SERVER_URL"] + "/" + os.environ["UPSTREAM_REPOSITORY"]
    version = tag.partition("-netstar.")[0]
    previous = previous_release(revision, upstream, published)
    path = f".github/release-notes/{tag}.md"
    sections = ["## 本版更新 · What's changed"]
    if git("ls-tree", revision, "--", path):
        text = git("show", f"{revision}:{path}").strip()
        if not text or len(text) > 16000 or "<!--" in text:
            raise ValueError(f"Invalid release notes in {path}")
        sections.append(text)
    else:
        exclude = ["^" + upstream]
        if previous:
            exclude.append("^refs/tags/" + previous)
        local = changes(site, revision, exclude, True)
        if local:
            sections.append("### NetStar 变更\n\n" + "\n".join(local))
        if previous and previous.partition("-netstar.")[0] != version:
            updates = changes(official, upstream, exclude[1:], False)
            sections.append(f"### 上游更新 · {version}\n\n" + ("\n".join(updates) or f"同步官方稳定版 `{version}`。"))
        if len(sections) == 1:
            sections.append(f"基于官方 `{version}` 的 NetStar 构建。请查看完整变更和下方构建记录。")
    label = f"{previous} → {tag}" if previous else "相对官方版本"
    sections.append(f"[完整变更 · {label}]({site}/compare/{previous or upstream}...{tag}) · "
                    f"[官方发布说明 · {version}]({official}/releases/tag/{version})")
    return "\n\n".join(sections)


if __name__ == "__main__":
    print(render(*sys.argv[1:], set(sys.stdin.read().splitlines())))
