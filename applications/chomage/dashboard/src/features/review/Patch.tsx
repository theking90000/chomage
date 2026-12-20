import { useState, type ReactNode } from 'react'
import { ChevronRight, Copy, FileCode2, RotateCcw } from 'lucide-react'
import { parsePatch, diffWordsWithSpace, type StructuredPatchHunk } from 'diff'
import { IconButton } from '@/ui'

interface Line {
  content: string
  sign: string
  old?: number
  next?: number
}

function lines(hunk: StructuredPatchHunk) {
  let old = hunk.oldStart,
    next = hunk.newStart
  return hunk.lines.map((raw): Line => ({
    sign: raw.charAt(0),
    content: raw.slice(1),
    old: raw.startsWith('+') ? undefined : old++,
    next: raw.startsWith('-') ? undefined : next++,
  }))
}

function changes(rows: Line[]) {
  const additions = rows.filter((row) => row.sign === '+').length
  const deletions = rows.filter((row) => row.sign === '-').length
  return (
    <span className="patchStats">
      <b>+{additions}</b>
      <b>−{deletions}</b>
    </span>
  )
}

function value(line: Line, rows: Line[]) {
  if (line.sign === ' ') return line.content
  const prefix = line.content.split(':')[0] + ':'
  const pair = rows.find(
    (row) => row.sign !== ' ' && row.sign !== line.sign && row.content.startsWith(prefix),
  )
  if (!pair) return line.content
  return diffWordsWithSpace(pair.content, line.content).map((part, i) =>
    part.removed ? null : part.added ? <mark key={i}>{part.value}</mark> : part.value,
  )
}

export interface FileControls {
  actions: ReactNode
  fields: Map<string, string>
  undo?: (key: string) => void
}

export function Patch({
  raw,
  controls,
}: {
  raw: string
  controls?: (path: string) => FileControls | undefined
}) {
  const [format, setFormat] = useState<'Unified' | 'Raw'>('Unified')
  const [copy, setCopy] = useState<{ raw: string; label: string }>()
  const files = parsePatch(raw).map((file) => ({
    path:
      (file.newFileName === '/dev/null' ? file.oldFileName : file.newFileName)?.replace(
        /^[ab]\//,
        '',
      ) ?? '',
    status:
      file.oldFileName === '/dev/null'
        ? 'New'
        : file.newFileName === '/dev/null'
          ? 'Deleted'
          : undefined,
    chunks: file.hunks.map((hunk) => ({ hunk, rows: lines(hunk) })),
  }))
  async function copyPatch() {
    try {
      await navigator.clipboard.writeText(raw)
      setCopy({ raw, label: 'Copied' })
    } catch {
      setCopy({ raw, label: 'Select and copy the raw patch.' })
      setFormat('Raw')
    }
  }
  return (
    <>
      <div className="spread patchToolbar">
        <div className="row">
          <b>
            {files.length} file{files.length === 1 ? '' : 's'} changed
          </b>
          {changes(files.flatMap((f) => f.chunks.flatMap((c) => c.rows)))}
        </div>
        <div className="row patchActions">
          <div className="seg">
            {(['Unified', 'Raw'] as const).map((mode) => (
              <button key={mode} aria-pressed={format === mode} onClick={() => setFormat(mode)}>
                {mode}
              </button>
            ))}
          </div>
          <IconButton icon={Copy} className="btn square" label="Copy patch" onClick={copyPatch} />
          {copy?.raw === raw && <small role="status">{copy.label}</small>}
        </div>
      </div>
      <pre id="raw" hidden={format !== 'Raw'}>
        {raw}
      </pre>
      <div id="unified" hidden={format !== 'Unified'} className="stack">
        {files.map((file) => {
          const edit = controls?.(file.path)
          return (
            <details key={file.path} className="patchFile" open>
              <summary>
                <ChevronRight size={16} className="caret" />
                <FileCode2 size={16} />
                <span className="path">{file.path}</span>
                {file.status && <span className="count">{file.status}</span>}
                {changes(file.chunks.flatMap((c) => c.rows))}
              </summary>
              {file.chunks.map(({ hunk, rows }) => (
                <div key={hunk.oldStart}>
                  <div className="hunk">
                    @@ -{hunk.oldLines ? hunk.oldStart : 0},{hunk.oldLines} +
                    {hunk.newLines ? hunk.newStart : 0},{hunk.newLines} @@
                  </div>
                  {rows.map((row, i) => {
                    const field = edit?.fields.get(
                      row.sign + String(row.sign === '+' ? row.next : row.old),
                    )
                    return (
                      <div
                        key={i}
                        className={
                          'patchRow ' + (row.sign === '+' ? 'insert' : row.sign === '-' ? 'remove' : '')
                        }
                      >
                        <span className="gutter">{row.old}</span>
                        <span className="gutter">{row.next}</span>
                        <span className="op">{row.sign}</span>
                        <span className="source">{value(row, rows)}</span>
                        {field && (
                          <IconButton
                            className="undoLine"
                            icon={RotateCcw}
                            label={'Discard change to ' + field}
                            onClick={() => edit?.undo?.(field)}
                          />
                        )}
                      </div>
                    )
                  })}
                </div>
              ))}
              {edit?.actions}
            </details>
          )
        })}
      </div>
    </>
  )
}
