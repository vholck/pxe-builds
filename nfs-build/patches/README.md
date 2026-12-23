# NFS-Ganesha source patches

Applied by [build-ganesha.sh](../build-ganesha.sh) in name order to Debian's source package of NFS-Ganesha, version `GANESHA_DEBIAN_VERSION` in [build.env](../../build.env) (9.14, from `trixie-backports`), after Debian's own patches. No fuzz is allowed: a patch that no longer applies fails the build. The names of the applied patches are in the image's `/nfs-ganesha.version`, in the line the container logs at start and in `build-info/nfs/build.json`.

Create a patch with `git diff` in a checkout of [nfs-ganesha](https://github.com/nfs-ganesha/nfs-ganesha) at tag `V9.14` (with `core.autocrlf=false`). `.gitattributes` marks `*.patch` as `-text`, so git never changes them.

Existing work and when each patch can go: [UPSTREAM-TRACKING.md](../../UPSTREAM-TRACKING.md). Why the package is built here: [UPSTREAM.md](../../UPSTREAM.md#nfs-ganesha-nfs-service).

## `0001-fix-toctou-races-in-nfsv4-open-and-close.patch`

Upstream commit [63a0710](https://github.com/nfs-ganesha/nfs-ganesha/commit/63a0710e5593a45ddc151ce3f113491a8be1de8b) (in V9.15), unchanged. Ganesha looked up the state of an open file without holding the lock under which it changes it. When a client's CLOSE and a new OPEN of the same file crossed, the server closed the state, answered the CLOSE with OK, and then answered the OPEN with the state it had just closed, one sequence number higher ([issue 1395](https://github.com/nfs-ganesha/nfs-ganesha/issues/1395)). The Linux client (NFSv4.1 and 4.2) takes that number as a sign that it missed an answer and waits 5 seconds for it inside `open()`.

A program started just as another copy of it ends does exactly this with its binary and libraries. On a Raspberry Pi 4 with a writable NFSv4.2 root (kernel 6.18.65) new SSH connections now and then got no banner for 5 to 15 seconds; the kernel stack of the hung process was in `update_open_stateid`.

Reproduced without a Pi (Linux 6.18 client, NFSv4.2, 2026-12-23), the image with Debian's package against this one:

| Run | Measured | Debian's 9.14 | With the patches |
|---|---|---|---|
| Read-only file, 20,000 rounds | 5 s waits in the client | 61 | 0 |
| | OPENs answered with a closed state | 101 | 0 |
| | CLOSE and OPEN crossed | 15,025 | 20,509 |
| | duration | 99.0 s | 8.3 s |
| Writable file, 20,000 rounds | 5 s waits in the client | 33 | 0 |
| | OPENs answered with a closed state | 53 | 0 |
| | CLOSE and OPEN crossed | 5,595 | 6,682 |
| | duration | 113.1 s | 46.5 s |
| 4,000 program starts | 5 s waits in the client | 3 | 0 |
| | CLOSE and OPEN crossed | 3,095 | 3,036 |
| | longest start | 5.174 s | 0.140 s |

One run each; no program reported an error in any of them. How often it happens varies: three earlier runs of the three tests, with the first of these patches, had 74, 40 and 14, then 42, 25 and 3, and 23, 16 and 2 waits with Debian's 9.14, and none with the patches. With NFSv4.1 the same runs gave 64, 52 and 11 waits with Debian's 9.14, and none with the patches. With NFSv4.0 there were none with either: the Linux client sends its OPENs and CLOSEs one after the other there, and none crossed. With the patches, part of the CLOSEs that lose the race are answered `NFS4ERR_BAD_STATEID`, which the Linux client accepts.

Longer runs, NFSv4.2: 40,000 program starts with `0001` to `0007` and no wait (longest 0.52 s); with all patches and the image's settings, 20 minutes of 24 processes that read, write, lock, create, rename and delete, and 8 more that wait for one lock (1.8 million operations): no error, no wrong content, no stuck thread, and the server's memory stayed at about 52 MiB.

## `0002-answer-bad-stateid-for-a-state-being-torn-down.patch`

The change proposed in [issue 1402](https://github.com/nfs-ganesha/nfs-ganesha/issues/1402), in no upstream version yet. With `0001`, a CLOSE that loses against another CLOSE of the same state can be answered `NFS4ERR_STALE`. That says the file itself is gone, and Linux turns it into `ESTALE`. The patch answers `NFS4ERR_BAD_STATEID`, as the same function already does in the other two places where it finds the state gone.

## `0003-do-not-keep-read-replies-in-the-nfsv4.1-reply-cache.patch`

Upstream commit [fedb178](https://github.com/nfs-ganesha/nfs-ganesha/commit/fedb178a22306b7b176dbd89a8a93b7d3ea58f5b) (in V15.12). Fixes CVE-2026-123042: the data of a READ answer was freed after sending while the NFSv4.1 reply cache still pointed to it, so a client that repeated the request was sent freed memory, which was then freed again. READ requests that ask to be cached now get `NFS4ERR_REP_TOO_BIG_TO_CACHE`. According to the commit the Linux client never asks for that.

## `0004-nfsacl-check-setacl-entry-counts-when-decoding.patch`

[Gerrit change 1264793](https://review.gerrithub.io/c/ffilz/nfs-ganesha/+/1264793), with the definition of `POSIX_ACL_MAX_ENTRIES` that V9.14 lacks. Fixes the overflow of CVE-2026-147502: an NFSv3 ACL request gives its number of entries twice, the buffer was sized by the first and filled by the second. It is by Suk Eunho, passed upstream's CI, and was not merged: another developer (IBM) proposed a broader change of his own instead, [43728c8](https://github.com/nfs-ganesha/nfs-ganesha/commit/43728c8c5ec45d4bb4855bbad5e8d442a9df18e2) (V16.0), which needs a changed RPC library (ntirpc) and does not fit V9.14.

For SETACL requests both make the same two checks: the first number is at most 4096, the second at most the first. 43728c8 adds the same checks where the server writes ACL answers from its own data, and limits lists that only a client decodes. One more difference: when the first number is 0, 43728c8 reads no second number, while this patch does, as Linux sends it (`nfsacl_encode()`).

`Enable_NFSACL` is off by default and in this image, but that does not protect V9.14: `nfs_rpc_valid_NFS()` accepts the ACL program on the NFS port without looking at the setting (read in the source).

`0003` and `0004` were checked by reading the code, by building, and by normal NFSv3 and NFSv4.2 use. The faults themselves were not provoked.

## `0005-terminate-owner-names-before-parsing-them.patch`

Upstream commit [6c076b4](https://github.com/nfs-ganesha/nfs-ganesha/commit/6c076b4ea9a963249987daa158808e33910e86e3) (in V9.16), unchanged. NFSv4 sends owners and groups as text (`1000`), without an end mark. `name2id()` copied one byte too many instead of ending the copy with a NUL. When the length is a multiple of 4 there is no padding either, so the byte after the name, whatever was in memory, became part of it:

- Usually the number parser, strict since V9.14, refused the name with `NFS4ERR_BADOWNER`, and `chown 1000:1000` failed with "Invalid argument". From then on Linux sends names instead of numbers for that mount (kernel log: `does not accept raw uid/gids. Reenabling the idmapper`).
- When that byte was a digit, the wrong group was stored without an error: `12345678` became `123456785`.

A name that was once accepted is cached, so the fault comes and goes. 1000 is the first normal user on Debian, Ubuntu and Raspberry Pi OS; system users have three digits and are not affected. NFSv3 sends numbers and is not affected.

Measured 2026-12-23, NFSv4.2, Linux 6.18 client, failed `chown` calls of 50 on a freshly started server:

| Owner:group | Debian's 9.14 | With the patches |
|---|---|---|
| 1000:1000, 1234:1234, 1000:4321, 12345678:12345678 | 50 each | 0 |
| 1:1, 65534:65534, 0:0, 1000 alone, :1000 alone | 0 | 0 |

In a Debian 13 root on a writable NFSv4.2 mount, Debian's 9.14 left the home directory of a new user owned by root (`useradd -m` reported no error), and `chown -R`, `install -o`, `tar -x` and `systemd-tmpfiles` failed for uid 1000. With the patches all of them work. Text that is not a plain number (`12ab`, `+100`, `0100`, `1000 `) is still refused.

## `0006-terminate-group-names-before-parsing-them.patch`

The part of upstream commit [4eeed97](https://github.com/nfs-ganesha/nfs-ganesha/commit/4eeed97f2ba16199d86f8fe41efb8bad7703e803) (V15.10) that completes `0005`: `decode_group()` made a terminated copy of the name but passed on the original. Adapted, because upstream changes the types of the functions at the same time. It has an effect only with `Idmapping_Active = false` in Ganesha's config; this image leaves that at its default (`true`), and there `0005` alone gives the same results. It is included so that the fault is closed for both settings.

## `0007-reserve-the-lease-before-taking-the-state-lock.patch`

Our own, against a side effect of `0001` that is still in V16.0. `0001` makes the server take the lock of a file's state and then check the client's lease. When the lease has run out, that check expires the client and closes all its files, for which it needs the same lock again: the thread waits for itself. The client gets no answer, and every other client that needs the state of this file waits as well.

NFSv4.1 and 4.2 check the lease earlier, without the lock. An NFSv4.0 client gets there when the server has heard nothing from it for 60 s and the first request after that is a CLOSE, OPEN_CONFIRM, OPEN_DOWNGRADE, LOCK with a known lock owner, or LOCKU. The time window is short: the server looks for such clients every 10 s, and once it has seen one, the client keeps its files and can go on where it was. The patch checks the lease first, as 9.14 does, and takes the lock after it.

Measured 2026-12-23 with a small NFSv4.0 client that sends each request itself, on a freshly started server each time:

| First request after the pause (each of the five above) | Debian's 9.14 | `0001` to `0006` | With `0007` |
|---|---|---|---|
| 3 s | OK | OK | OK |
| 61 s | `NFS4ERR_EXPIRED` | no answer, and a second client's OPEN of the file gets none either | `NFS4ERR_EXPIRED` |
| 75 s and 130 s | OK | OK | OK |

A Linux client was not seen to run into it: with its traffic blocked for 40 to 130 s and 20 files closed just before the end or after it, its first requests were RENEW and GETATTR, RENEW made the lease valid again, and every CLOSE was answered, with and without `0007`.

## `0008-shorten-the-name-of-an-unknown-lock-owner.patch`

Upstream commit [b0ede09](https://github.com/nfs-ganesha/nfs-ganesha/commit/b0ede09547c6e876719bdf9915e7bd32dc93fd03) (in V15.10), unchanged. When a program asks to wait for a lock that another one holds, the server answers "denied" and names the holder. It has no name at hand there and sent `ganesha_unknown_owner`, 21 bytes. That is allowed, but Linux 6.12 and later have room for 20, take the answer as damaged, and the program gets `EIO` instead of waiting (NFSv4.1 and 4.2). The name is now `ganesha_unknown`.

## `0009-describe-the-conflict-in-the-reply-to-a-blocked-lock.patch`

Upstream commit [52f964a](https://github.com/nfs-ganesha/nfs-ganesha/commit/52f964a87f46d5c50d96c10ef4a22dd2cc7aa0d8) (in V15.10), unchanged. The same answer says which range is locked and how. These fields were never filled in, so the client was sent whatever was in the server's memory there. Linux does not use them.

Measured 2026-12-23 with both, Linux 6.18 client, programs that take the same lock again and again and wait for each other:

| Eight programs, NFSv4.2, 40 s | Debian's 9.14 | With the patches | With `Blocking_Locks = false` too (this image) |
|---|---|---|---|
| `EIO` | 27,541 | 0 | 0 |
| locks obtained | 1 | 6 | 13,556 |
| longest wait for a lock | - | 125 s | 31 s |

NFSv4.1 gives the same picture. NFSv4.0 has no `EIO` with any of them, 6 to 8 locks without the setting and 13,302 with it. The setting is in [start.sh](../start.sh); reason in [UPSTREAM.md](../../UPSTREAM.md#nfs-ganesha-nfs-service).
