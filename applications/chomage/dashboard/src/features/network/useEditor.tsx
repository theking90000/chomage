import { useState } from 'react'
import { useSearchParams } from 'react-router'
import { useData } from '@/data'
import { Dialog, Empty } from '@/ui'
import { Editor, type EditorTarget } from './Editor'
import { networkView } from './routing'

export function useEditor(lockApp = false) {
  const { snapshot, resources } = useData()
  const view = networkView(resources, snapshot.pods)
  const [params, setParams] = useSearchParams()
  const [local, setLocal] = useState<EditorTarget>()
  const key = params.get('edit')
  const target =
    local ??
    (key
      ? [...view.applications, ...view.zones, ...view.endpoints, ...view.gateways, ...view.routes].find(
          (item) => item.kind + '/' + item.id === key,
        )
      : undefined)

  function close() {
    setLocal(undefined)
    if (key) {
      const next = new URLSearchParams(params)
      next.delete('edit')
      setParams(next, { replace: true })
    }
  }

  const editor = target ? (
    <Editor
      key={'id' in target ? target.kind + '/' + target.id : target.kind}
      target={target}
      onOpen={setLocal}
      onClose={close}
      view={view}
      lockApp={lockApp}
    />
  ) : key ? (
    <Dialog title="Resource unavailable" onClose={close}>
      <Empty>This resource is no longer in the proposed configuration.</Empty>
    </Dialog>
  ) : null

  return { view, open: setLocal, editor }
}
