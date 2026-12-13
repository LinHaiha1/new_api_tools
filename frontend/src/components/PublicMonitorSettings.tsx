import { useEffect, useState, type FormEvent } from 'react'
import { Globe } from 'lucide-react'
import { useAuth } from '../contexts/AuthContext'
import { apiFetch, createAuthHeaders } from '../lib/api'
import { useToast } from './Toast'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogDescription, DialogHeader, DialogTitle, DialogTrigger } from './ui/dialog'
import { Input } from './ui/input'

interface MonitorConfig {
  enabled: boolean
  name: string
  group: string
  model: string
  probe_enabled: boolean
  interval_minutes: number
  reasoning_effort: string
  base_url: string
  allowed_base_urls: string[]
  key_configured: boolean
  key_mask: string
  question: string
  answer: string
}

type Props = { groups: { group_name: string; models: string[] }[] }
const endpoint = (import.meta.env.VITE_API_URL || '') + '/api/model-monitor/config'

export function PublicMonitorSettings({ groups }: Props) {
  const { token } = useAuth()
  const { showToast } = useToast()
  const [open, setOpen] = useState(false)
  const [config, setConfig] = useState<MonitorConfig | null>(null)
  const [error, setError] = useState('')
  const [saving, setSaving] = useState(false)
  const [clearKey, setClearKey] = useState(false)
  const [baseUrl, setBaseUrl] = useState('')
  const changingKey = config?.key_configured && config.base_url !== baseUrl

  useEffect(() => {
    if (!open) return
    const controller = new AbortController()
    setConfig(null)
    setClearKey(false)
    setError('')
    apiFetch(endpoint, { headers: createAuthHeaders(token), signal: controller.signal })
      .then(response => response.json())
      .then(result => {
        if (controller.signal.aborted) return
        if (result.success && Array.isArray(result.data?.allowed_base_urls)) {
          setConfig(result.data)
          setBaseUrl(result.data.base_url)
        } else setError(result.message || '读取配置失败')
      })
      .catch(() => {
        if (!controller.signal.aborted) setError('读取配置失败，请关闭后重试')
      })
    return () => controller.abort()
  }, [open, token])

  async function save(event: FormEvent<HTMLFormElement>) {
    event.preventDefault()
    if (!config || saving) return
    setSaving(true)
    setError('')
    try {
      const body = Object.fromEntries(new FormData(event.currentTarget))
      const response = await apiFetch(endpoint, {
        method: 'PUT',
        headers: createAuthHeaders(token),
        body: JSON.stringify({
          name: String(body.name).trim(),
          group: String(body.group).trim(),
          model: String(body.model).trim(),
          enabled: !!body.enabled,
          probe_enabled: !!body.probe_enabled,
          interval_minutes: Number(body.interval_minutes),
          reasoning_effort: body.reasoning_effort,
          base_url: baseUrl,
          api_key: clearKey ? '' : String(body.api_key || '').trim(),
          clear_key: clearKey,
          question: String(body.question).trim(),
          answer: String(body.answer).trim(),
        }),
      })
      const result = await response.json()
      if (!response.ok || !result.success) {
        setError(result.message || result.error || '保存失败')
        return
      }
      setOpen(false)
      showToast('success', '公开监控设置已保存')
    } catch {
      setError('保存失败，请检查网络后重试')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Dialog open={open} onOpenChange={next => { if (!saving) setOpen(next) }}>
      <DialogTrigger asChild>
        <Button variant="outline" size="sm"><Globe className="mr-2 h-4 w-4" />公开监控</Button>
      </DialogTrigger>
      <DialogContent className="grid-cols-1 sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>首页公开监控</DialogTitle>
          <DialogDescription>仅展示一条专线近 6 小时的状态，每格 15 分钟。无调用时服务默认显示绿色，未取得答题结果时检测格为灰色。</DialogDescription>
        </DialogHeader>
        {!config && error && <p role="alert" className="text-sm text-destructive">{error}</p>}
        {!config && !error && <p className="text-sm">正在读取配置…</p>}
        {config && (
          <form onSubmit={save} className="grid grid-cols-1 gap-4 text-sm" autoComplete="off">
            <label className="flex items-center gap-2">
              <input type="checkbox" name="enabled" checked={config.enabled}
                onChange={e => setConfig({ ...config, enabled: e.target.checked })} />
              允许访客查看
            </label>
            <label className="grid gap-1.5">公开名称
              <Input name="name" placeholder="Claude 专线" defaultValue={config.name} required={config.enabled} />
            </label>
            <label className="grid gap-1.5">令牌分组
              <Input name="group" list="monitor-groups" required={config.enabled} value={config.group}
                onChange={e => setConfig({ ...config, group: e.target.value, model: '' })} />
              <datalist id="monitor-groups">
                {groups.map(group => <option key={group.group_name} value={group.group_name} />)}
              </datalist>
            </label>
            <label className="grid gap-1.5">监控模型
              <Input name="model" list="monitor-models" required={config.enabled} value={config.model}
                onChange={e => setConfig({ ...config, model: e.target.value })} />
              <datalist id="monitor-models">
                {groups.find(g => g.group_name === config.group)?.models?.map(model => <option key={model} value={model} />)}
              </datalist>
            </label>
            <div className="rounded-lg border bg-muted/30 p-3 space-y-3">
              <label className="flex items-center gap-2">
                <input type="checkbox" name="probe_enabled" checked={config.probe_enabled} disabled={clearKey}
                  onChange={e => setConfig({ ...config, probe_enabled: e.target.checked })} />
                开启定时降智检测
              </label>
              <p className="text-xs text-muted-foreground">定时提问会产生真实调用费用。请确保检测密钥属于所选分组，答错仅供参考。</p>
              <label className="flex items-center gap-2">
                每 <Input className="w-24 h-8" type="number" name="interval_minutes" min={1} max={1440} required defaultValue={config.interval_minutes} /> 分钟一次
              </label>
              <label className="grid gap-1.5">模型思考等级
                <select className="h-10 min-w-0 rounded-md border border-input bg-background px-2"
                  name="reasoning_effort" defaultValue={config.reasoning_effort || 'low'}>
                  {['low', 'medium', 'high', 'xhigh', 'max'].map(level => (
                    <option key={level} value={level}>{level}</option>
                  ))}
                </select>
              </label>
              <p className="text-xs text-muted-foreground">仅用于定时检测。较高等级可能增加耗时和费用，支持范围取决于上游模型。</p>
              <label className="grid gap-1.5">检测地址（服务端预设的 Docker 内网地址）
                <select className="h-10 min-w-0 rounded-md border border-input bg-background px-2"
                  value={baseUrl} onChange={event => setBaseUrl(event.target.value)} required>
                  {config.allowed_base_urls.map(url => <option key={url} value={url}>{url}</option>)}
                </select>
              </label>
              {changingKey && <p className="text-xs text-muted-foreground">切换地址时必须重新输入密钥或勾选清空密钥。</p>}
              <label className="grid gap-1.5">API 密钥
                <Input key={baseUrl} type="password" name="api_key" autoComplete="new-password" disabled={clearKey}
                  required={changingKey}
                  placeholder={config.key_configured && !changingKey ? '留空保留原密钥，输入新密钥可替换' : '输入专用检测密钥'} />
              </label>
              {!config.key_configured && config.probe_enabled && <p className="text-xs text-amber-700 dark:text-amber-400">尚未配置密钥。可先保存设置，填入密钥并保存后才会定时检测。</p>}
              {config.key_configured && (
                <label className="flex flex-wrap items-center gap-2">
                  <input type="checkbox" checked={clearKey} onChange={e => {
                    setClearKey(e.target.checked)
                    if (e.target.checked) setConfig({ ...config, probe_enabled: false })
                  }} />
                  清空已保存的密钥 {config.key_mask} 并关闭检测
                </label>
              )}
              <p className="text-xs text-amber-700 dark:text-amber-400">密钥以明文保存在服务器私有文件中，保存后页面仅显示部分字符。建议使用单独限额的密钥。</p>
              <label className="grid gap-1.5">检测题目
                <textarea name="question" className="min-h-28 resize-y rounded-md border border-input bg-background p-3"
                  rows={6} required maxLength={8192} defaultValue={config.question} placeholder="请在题目中指定回答格式，例如只输出数字。" />
              </label>
              <label className="grid gap-1.5">标准答案
                <Input name="answer" required maxLength={512} defaultValue={config.answer} />
              </label>
            </div>
            {error && <p role="alert" className="text-sm text-destructive">{error}</p>}
            <div className="flex items-center justify-between">
              <a href="/compact.html" target="_blank" rel="noreferrer" className="text-primary hover:underline">查看已发布页面 ↗</a>
              <Button disabled={saving} type="submit">{saving ? '正在保存…' : '保存设置'}</Button>
            </div>
          </form>
        )}
      </DialogContent>
    </Dialog>
  )
}
