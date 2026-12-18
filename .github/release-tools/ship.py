#!/usr/bin/env python3
"""Preview a downstream release, or publish it after the branch checks pass."""
import argparse
import os
from pathlib import Path
import re
import subprocess
import sys

from downstream_checks import REPO, wait_for_checks, wait_for_release
from downstream_release import VERSION_RE

VERSION = Path('backend/cmd/server/VERSION')
DOC = Path('DOWNSTREAM.md')


def git(*args):
    return subprocess.check_output(['git', *args], text=True).strip()


def check_checkout():
    branch = git('branch', '--show-current')
    base = branch.removeprefix('release/')
    if branch != 'release/' + base or not VERSION_RE.fullmatch(base + '-zy.1'):
        raise ValueError('expected release/X.Y.Z')
    for options in ([], ['--push']):
        url = git('remote', 'get-url', '--all', *options, 'origin')
        if not re.fullmatch(r'(?:git@github\.com:|https://github\.com/)' + REPO + r'(?:\.git)?', url):
            raise ValueError(f'origin must point to github.com/{REPO}')
    if git('status', '--porcelain', '--untracked-files=normal'):
        raise ValueError('commit or set aside local changes first')
    return base


def latest_revision(base, refs):
    prefix = f'refs/tags/v{base}-zy.'
    return max((int(name[len(prefix):]) for name in refs
                if name.startswith(prefix) and VERSION_RE.fullmatch(name.removeprefix('refs/tags/v'))),
               default=0)


def base_number(version):
    return tuple(map(int, version.split('-')[0].split('.')))


def update_doc(text, base, version):
    tag = 'v' + version
    for prefix, line in (
        ('- 集成分支为', f'- 集成分支为 `release/{base}`，二开版本为 `{version}`，发布 tag 为 `{tag}`。'),
        ('本次升级信息见', f'本次升级信息见 [{tag} 发布说明](deploy/releases/{tag}.md)。'),
    ):
        text, count = re.subn('^' + prefix + '.*$', line, text, flags=re.MULTILINE)
        if count != 1:
            raise ValueError(f'{DOC} must contain one line starting with {prefix}')
    return text


def release_notes(base, version, changes):
    if not changes.strip():
        raise ValueError('empty release notes')
    return (f'# v{version}\n\n基于官方 [v{base}](https://github.com/Wei-Shaw/sub2api/releases/tag/v{base})。\n\n'
            f'## 主要变化\n\n{changes.strip()}\n\n## 升级\n\n'
            f'发布产物包括 Linux amd64 和 arm64 安装包、`checksums.txt` 以及双架构镜像 `ghcr.io/{REPO}:{version}`。\n')


def lint():
    ci = Path('.github/workflows/backend-ci.yml').read_text()
    match = re.search(r'golangci/golangci-lint-action@\S+\s+with:\s+version: v(\S+)', ci)
    go = re.search(r'^go (\S+)', Path('backend/go.mod').read_text(), re.MULTILINE)
    if not match or not go:
        raise ValueError('cannot read Go or golangci-lint version from project files')
    version = match.group(1)
    env = dict(os.environ, GOTOOLCHAIN='go' + go.group(1), GOOS='linux', GOARCH='amd64', CGO_ENABLED='0')
    target = subprocess.check_output(['go', 'env', 'GOHOSTOS', 'GOHOSTARCH'], text=True, env=env).split()
    cached = Path.home() / '.cache/golangci-lint-tools' / f'golangci-lint-{version}-{"-".join(target)}/golangci-lint'
    binary = cached if cached.is_file() else 'golangci-lint'
    if subprocess.check_output([binary, 'version', '--short'], text=True).strip() != version:
        raise ValueError(f'install golangci-lint v{version}')
    subprocess.run([binary, 'run', '--timeout=30m', './...'], cwd='backend', env=env, check=True)


def publish(branch, version, sha, message):
    tag = 'v' + version
    remote = 'refs/heads/' + branch
    subprocess.run(['git', 'push', '--no-follow-tags', 'origin', f'{sha}:{remote}'], check=True)
    wait_for_checks(version, sha)
    if git('ls-remote', 'origin', remote) != f'{sha}\t{remote}':
        raise ValueError('release branch moved during CI')
    if git('tag', '-l', tag):
        if (git('rev-parse', f'refs/tags/{tag}^{{commit}}') != sha or
                git('tag', '-l', '--format=%(contents)', tag) != message.strip()):
            raise ValueError(f'existing local tag {tag} does not match the release')
    else:
        subprocess.run(['git', 'tag', '-a', '--cleanup=verbatim', '-F', '-', tag, sha],
                       input=message, text=True, check=True)
    subprocess.run(['git', 'push', '--no-follow-tags', 'origin', 'refs/tags/' + tag], check=True)
    wait_for_release(version, sha)


def prepare(version, doc, notes, body, subject):
    original = VERSION.read_bytes()
    VERSION.write_text(version + '\n')
    try:
        lint()
    except (OSError, ValueError, subprocess.CalledProcessError, KeyboardInterrupt):
        if VERSION.read_text() == version + '\n':
            VERSION.write_bytes(original)
        raise
    DOC.write_text(doc)
    notes.write_text(body)
    files = [VERSION, DOC, notes]
    subprocess.run(['git', 'add', '--', *files], check=True)
    subprocess.run(['git', 'diff', '--cached', '--check', '--', *files], check=True)
    subprocess.run(['git', 'commit', '-m', subject, '--', *files], check=True)
    return git('rev-parse', 'HEAD')


def ship(args):
    base = check_checkout()
    branch = 'release/' + base
    remote = git('ls-remote', 'origin', 'refs/tags/v*-zy.*', f'refs/heads/{branch}')
    refs = {ref: sha for sha, ref in (row.split() for row in remote.splitlines())}
    revision = latest_revision(base, refs)
    previous = f'{base}-zy.{revision}' if revision else base
    current = VERSION.read_text().strip()
    version = f'{base}-zy.{revision + 1}'
    sha = git('rev-parse', 'HEAD')
    if args.resume and revision and current == previous:
        if refs.get(f'refs/tags/v{current}^{{}}') != sha:
            raise ValueError(f'v{current} already exists at another commit')
        version = current
    elif current != (version if args.resume else previous):
        raise ValueError(f'unexpected VERSION {current}, check remote tags or use --resume')
    tag = 'v' + version
    notes = Path(f'deploy/releases/{tag}.md')
    subject = f'chore(release): prepare {tag}'
    doc = update_doc(DOC.read_text(), base, version)
    if args.resume:
        body = notes.read_text()
        if (git('log', '-1', '--format=%s') != subject or DOC.read_text() != doc
                or not body.startswith(f'# {tag}\n\n')):
            raise ValueError(f'HEAD does not match the prepared release {tag}')
    else:
        if notes.exists() or git('tag', '-l', tag):
            raise ValueError(f'{tag} already has local notes or a tag')
        body = release_notes(base, version, args.notes.read_text())

    previous_ref = f'refs/tags/v{previous}'
    start = refs.get(previous_ref + '^{}', refs.get(previous_ref, previous_ref))
    if version != previous and f'refs/heads/{branch}' in refs:
        subprocess.run(['git', 'merge-base', '--is-ancestor', refs[f'refs/heads/{branch}'], sha], check=True)
    subprocess.run(['git', 'merge-base', '--is-ancestor', start, sha], check=True)
    commits = git('log', '--format=%s', f'{start}..{sha}')
    if re.search(r'^(fixup|squash|amend)! ', commits, re.MULTILINE):
        raise ValueError('fold fixup/squash commits into their features first')
    print(f'{branch} → {tag}\n{commits}\n\n{body}', flush=True)
    if not args.publish:
        return
    # Every full downstream release also moves Latest and the rolling image tags.
    for ref in refs:
        other = ref.removeprefix('refs/tags/v')
        if VERSION_RE.fullmatch(other) and base_number(other) > base_number(base):
            raise ValueError(f'newer release series exists: v{other}')
    subprocess.run(['gh', 'auth', 'status', '--hostname', 'github.com'], check=True, stdout=subprocess.DEVNULL)
    if version == previous:
        wait_for_release(version, sha)
        return
    if not args.resume:
        sha = prepare(version, doc, notes, body, subject)
    elif refs.get(f'refs/heads/{branch}') != sha:
        lint()
    publish(branch, version, sha, 'Sub2API ' + body.removeprefix('# '))


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    source = parser.add_mutually_exclusive_group(required=True)
    source.add_argument('--notes', type=Path, help='Markdown changes to include under 主要变化')
    source.add_argument('--resume', action='store_true', help='use the prepared release commit at HEAD')
    parser.add_argument('--publish', action='store_true', help='commit, push, wait for CI, tag and verify')
    args = parser.parse_args()
    if args.notes:
        args.notes = args.notes.resolve()
    os.chdir(Path(__file__).resolve().parents[2])
    try:
        ship(args)
    except (ValueError, OSError, RuntimeError, subprocess.CalledProcessError) as error:
        sys.exit(str(error))
