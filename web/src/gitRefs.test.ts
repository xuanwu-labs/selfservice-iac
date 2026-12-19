import { afterEach, beforeEach, describe, expect, it, vi } from 'vitest'

import { createGitRefsFetcher, type GitRefs } from './gitRefs'

const refs: GitRefs = { branches: ['main'], tags: ['v1.0.0'] }

function deferred<T>() {
  let resolve!: (value: T) => void
  let reject!: (reason?: unknown) => void
  const promise = new Promise<T>((res, rej) => {
    resolve = res
    reject = rej
  })
  return { promise, resolve, reject }
}

describe('createGitRefsFetcher（Git ref 拉取的防抖与过期结果丢弃）', () => {
  beforeEach(() => {
    vi.useFakeTimers()
  })
  afterEach(() => {
    vi.useRealTimers()
  })

  it('debounces rapid schedules into one fetch (last value wins)', async () => {
    const fetch = vi.fn().mockResolvedValue(refs)
    const onRefs = vi.fn()
    const onLoading = vi.fn()
    const f = createGitRefsFetcher(fetch, onRefs, onLoading)

    f.schedule('https://git.example.com/a')
    vi.advanceTimersByTime(299)
    expect(fetch).not.toHaveBeenCalled()
    f.schedule('https://git.example.com/b') // second keystroke inside the window
    vi.advanceTimersByTime(300)

    expect(fetch).toHaveBeenCalledTimes(1)
    expect(fetch).toHaveBeenCalledWith('https://git.example.com/b', undefined)
    await vi.runAllTimersAsync()
    expect(onRefs).toHaveBeenCalledWith(refs)
  })

  it('reports loading synchronously and clears it after resolution', async () => {
    const d = deferred<GitRefs>()
    const fetch = vi.fn().mockReturnValue(d.promise)
    const onRefs = vi.fn()
    const onLoading = vi.fn()
    const f = createGitRefsFetcher(fetch, onRefs, onLoading)

    f.schedule('https://git.example.com/a')
    expect(onLoading).toHaveBeenLastCalledWith(true)
    vi.advanceTimersByTime(300)
    d.resolve(refs)
    await vi.runAllTimersAsync()
    expect(onLoading).toHaveBeenLastCalledWith(false)
  })

  it('discards a stale in-flight response once a newer value is scheduled', async () => {
    const first = deferred<GitRefs>()
    const second = deferred<GitRefs>()
    const fetch = vi
      .fn()
      .mockReturnValueOnce(first.promise)
      .mockReturnValueOnce(second.promise)
    const onRefs = vi.fn()
    const f = createGitRefsFetcher(fetch, onRefs, vi.fn())

    f.schedule('https://git.example.com/a')
    vi.advanceTimersByTime(300) // first fetch now in flight
    f.schedule('https://git.example.com/b') // value changed: first result is stale
    vi.advanceTimersByTime(300)

    first.resolve(refs) // stale response lands late
    await vi.runAllTimersAsync()
    expect(onRefs).not.toHaveBeenCalled()

    second.resolve({ branches: ['dev'], tags: [] })
    await vi.runAllTimersAsync()
    expect(onRefs).toHaveBeenCalledTimes(1)
    expect(onRefs).toHaveBeenCalledWith({ branches: ['dev'], tags: [] })
  })

  it('ignores non-http(s)/git@ URLs without fetching or flipping loading', () => {
    const fetch = vi.fn().mockResolvedValue(refs)
    const onLoading = vi.fn()
    const f = createGitRefsFetcher(fetch, vi.fn(), onLoading)

    expect(f.schedule('')).toBe(false)
    expect(f.schedule('ssh://git@example.com/x')).toBe(false)
    expect(fetch).not.toHaveBeenCalled()
    expect(onLoading).not.toHaveBeenCalled()
  })

  it('cancel drops the pending timer and invalidates in-flight responses', async () => {
    const d = deferred<GitRefs>()
    const fetch = vi.fn().mockReturnValue(d.promise)
    const onRefs = vi.fn()
    const onLoading = vi.fn()
    const f = createGitRefsFetcher(fetch, onRefs, onLoading)

    f.schedule('https://git.example.com/a')
    vi.advanceTimersByTime(300) // fetch in flight
    f.cancel()
    d.resolve(refs)
    await vi.runAllTimersAsync()

    expect(onRefs).not.toHaveBeenCalled()
    expect(onLoading).toHaveBeenLastCalledWith(false)
  })
})
