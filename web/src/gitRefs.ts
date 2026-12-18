// gitRefs.ts: debounced, stale-discarding fetcher for remote git refs.
//
// The registration form used to call listGitRefs on every keystroke of the
// git source input (one backend ls-remote per character). This wrapper:
//   - debounces schedules (default 300ms) so a burst of keystrokes fires a
//     single request for the last value;
//   - tags each request with a sequence number and drops responses that are
//     no longer the latest (value changed mid-flight or the fetcher was
//     cancelled on unmount);
//   - reports loading synchronously on schedule and clears it when the
//     latest request settles (or on cancel).
// Pure logic — the component supplies the fetch fn and the state setters.

export interface GitRefs {
  branches: string[]
  tags: string[]
}

export interface GitRefsFetcher {
  /**
   * Schedule a debounced fetch. Returns false (no-op) when gitUrl is not an
   * http(s) URL or a git@ scp-style address — same gate the page used inline.
   */
  schedule(gitUrl: string, credentialId?: string): boolean
  /** Drop the pending timer and invalidate any in-flight response. */
  cancel(): void
}

function isFetchable(gitUrl: string): boolean {
  return !!gitUrl && (/^https?:\/\//.test(gitUrl) || gitUrl.startsWith('git@'))
}

export function createGitRefsFetcher(
  listGitRefs: (gitSource: string, credentialId?: string) => Promise<GitRefs>,
  onRefs: (refs: GitRefs | null) => void,
  onLoadingChange: (loading: boolean) => void,
  delayMs = 300,
): GitRefsFetcher {
  let timer: ReturnType<typeof setTimeout> | null = null
  let latest = 0

  const schedule = (gitUrl: string, credentialId?: string): boolean => {
    if (!isFetchable(gitUrl)) return false
    if (timer) clearTimeout(timer)
    const seq = ++latest
    onLoadingChange(true)
    timer = setTimeout(() => {
      timer = null
      listGitRefs(gitUrl, credentialId)
        .then((refs) => {
          if (latest === seq) onRefs(refs)
        })
        .catch(() => {
          if (latest === seq) onRefs(null)
        })
        .finally(() => {
          if (latest === seq) onLoadingChange(false)
        })
    }, delayMs)
    return true
  }

  const cancel = () => {
    if (timer) {
      clearTimeout(timer)
      timer = null
    }
    latest++ // invalidate any in-flight response
    onLoadingChange(false)
  }

  return { schedule, cancel }
}
