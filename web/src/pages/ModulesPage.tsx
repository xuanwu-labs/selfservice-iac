import { useEffect, useMemo, useState } from 'react'
import {
  AutoComplete,
  Button,
  Card,
  Collapse,
  Empty,
  Form,
  Input,
  Modal,
  Select,
  Space,
  Table,
  Tag,
  Typography,
  message,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  fetchModules,
  listCredentials,
  listModuleSources,
  listTeams,
  publishCatalogItem,
  registerModule,
  type CatalogLayer,
  type Credential,
  type Module,
  type ModuleSource,
  type ModuleStatus,
  type Team,
} from '../api'

const { Text } = Typography

const statusColor: Partial<Record<ModuleStatus, string>> = {
  ready: 'green',
  validated: 'green',
  extracting: 'blue',
  pending_validation: 'blue',
  failed: 'red',
  validation_failed: 'red',
  deprecated: 'default',
}
const statusLabel: Partial<Record<ModuleStatus, string>> = {
  ready: '可用',
  validated: '已验证',
  extracting: '契约提取中',
  pending_validation: '待验证',
  failed: '失败',
  validation_failed: '验证失败',
  deprecated: '已废弃',
}

interface RegisterForm {
  gitSource: string
  modulePath: string
  version: string
  provider: string
  displayName: string
  team: string
  // gitCredentialId: optional credentials.id (kind=git) for private repos.
  // When the operator picks a module source from the dropdown, this is auto-
  // filled from the source's attached credential. Empty = public repo.
  gitCredentialId?: string
}

interface PublishForm {
  displayName: string
  category: string
  layer: CatalogLayer
  ownerTeamId: string
}

const layerOptions: { value: CatalogLayer; label: string }[] = [
  { value: 'global', label: '全局层 (global)' },
  { value: 'middleware', label: '中间件层 (middleware)' },
  { value: 'application', label: '应用层 (application)' },
]

const categoryOptions = [
  { value: 'database', label: '数据库 (database)' },
  { value: 'compute', label: '计算 (compute)' },
  { value: 'network', label: '网络 (network)' },
  { value: 'storage', label: '存储 (storage)' },
  { value: 'middleware', label: '中间件 (middleware)' },
]

// Provider dropdown — includes built-in (null/local/random) and real cloud
// providers. null = 内置零下载, used for logic-only tests.
const providerOptions = [
  { label: 'null (内置, 零下载)', value: 'null' },
  { label: 'random (内置)', value: 'random' },
  { label: 'local (内置)', value: 'local' },
  { label: 'alicloud', value: 'alicloud' },
  { label: 'aws', value: 'aws' },
  { label: 'azure', value: 'azure' },
]

export default function ModulesPage() {
  const [modules, setModules] = useState<Module[]>([])
  const [loading, setLoading] = useState(false)
  const [activeKey, setActiveKey] = useState<string[]>([])
  const [form] = Form.useForm<RegisterForm>()
  const [publishForm] = Form.useForm<PublishForm>()
  const [publishOpen, setPublishOpen] = useState(false)
  const [publishTarget, setPublishTarget] = useState<Module | null>(null)
  const [publishing, setPublishing] = useState(false)
  // W5: teams / module sources / git credentials come from the Admin config
  // (Connect AdminService). Replaces the old hardcoded teamOptions and the
  // localStorage git-token fallback.
  const [teams, setTeams] = useState<Team[]>([])
  const [moduleSources, setModuleSources] = useState<ModuleSource[]>([])
  const [gitCreds, setGitCreds] = useState<Credential[]>([])

  const teamOptions = teams.map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))

  // gitSourceOptions powers the AutoComplete dropdown. The label shows the
  // source name + git URL; selecting one auto-fills gitSource AND the
  // credential (Delegation: pick once, never re-enter).
  const gitSourceOptions = moduleSources.map((s) => ({
    label: `${s.name} — ${s.gitUrl}`,
    value: s.gitUrl,
    source: s,
  }))

  const load = () => {
    setLoading(true)
    fetchModules()
      .then((data) => {
        setModules(data)
        setLoading(false)
      })
      .catch(() => {
        setLoading(false)
      })
  }

  useEffect(() => {
    load()
    // W5: pull Admin-managed teams / sources / credentials for the dropdowns.
    listTeams().then(setTeams).catch(() => {})
    listModuleSources().then(setModuleSources).catch(() => {})
    listCredentials('git').then(setGitCreds).catch(() => {})
  }, [])

  const openPublish = (mod: Module) => {
    setPublishTarget(mod)
    publishForm.setFieldsValue({
      displayName: mod.name,
      category: 'database',
      layer: 'application',
      ownerTeamId: '',
    })
    setPublishOpen(true)
  }

  // onSelectGitSource: when the operator picks a preset source, auto-fill the
  // credential. If they typed a custom URL, leave the credential blank (they
  // must select one manually for a private repo).
  const onSelectGitSource = (value: string, option: any) => {
    const src: ModuleSource | undefined = option?.source
    if (src) {
      form.setFieldValue('gitCredentialId', src.credentialId || undefined)
    }
  }

  const handleRegister = async () => {
    try {
      const values = await form.validateFields()
      const result = await registerModule({
        gitSource: values.gitSource,
        modulePath: values.modulePath,
        version: values.version,
        provider: values.provider,
        name: values.displayName,
        ownerTeamId: values.team,
        gitCredentialId: values.gitCredentialId,
      })
      message.success(`已注册模块 ${values.displayName}@${values.version}`)
      form.resetFields()
      load()

      // Offer to publish to the catalog immediately.
      Modal.confirm({
        title: '是否发布到服务目录?',
        content: `模块 ${values.displayName} 已成功注册（version_id=${result.moduleVersionId}）。是否立即将其发布为服务目录项？`,
        okText: '发布',
        cancelText: '稍后',
        onOk: () => {
          // Seed the publish modal with the freshly registered module.
          openPublish({
            id: result.moduleId,
            name: values.displayName,
            gitSource: values.gitSource,
            modulePath: values.modulePath,
            version: values.version,
            provider: values.provider,
            varCount: 0,
            outputCount: 0,
            status: result.status,
            moduleVersionId: result.moduleVersionId,
          })
        },
      })
    } catch (err: any) {
      // Connect errors carry a `code` / `message`; surface them.
      if (err?.message) {
        message.error(`注册失败：${err.message}`)
      }
      // field validation handled by Form
    }
  }

  const handlePublish = async () => {
    if (!publishTarget?.moduleVersionId) {
      message.error('缺少 module_version_id，无法发布。请重新注册或联系管理员。')
      return
    }
    try {
      const values = await publishForm.validateFields()
      setPublishing(true)
      const item = await publishCatalogItem({
        moduleVersionId: publishTarget.moduleVersionId,
        displayName: values.displayName,
        category: values.category,
        layerLogicalId: values.layer,
        ownerTeamId: values.ownerTeamId,
      })
      message.success(`已发布到服务目录（id=${item.id}）`)
      setPublishOpen(false)
      publishForm.resetFields()
    } catch (err: any) {
      if (err?.message) {
        message.error(`发布失败：${err.message}`)
      }
    } finally {
      setPublishing(false)
    }
  }

  const columns: ColumnsType<Module> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: 'Git 源', dataIndex: 'gitSource', key: 'gitSource', ellipsis: true },
    { title: '模块路径', dataIndex: 'modulePath', key: 'modulePath', ellipsis: true },
    { title: '版本', dataIndex: 'version', key: 'version' },
    { title: 'Provider', dataIndex: 'provider', key: 'provider' },
    { title: '变量数', dataIndex: 'varCount', key: 'varCount' },
    { title: '输出数', dataIndex: 'outputCount', key: 'outputCount' },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s: ModuleStatus) => <Tag color={statusColor[s]}>{statusLabel[s] ?? s}</Tag>,
    },
    {
      title: '操作',
      key: 'action',
      render: (_, record) => (
        <Space>
          <Button
            type="link"
            disabled={!record.contractJson}
            onClick={() =>
              setActiveKey((prev) => (prev.includes(record.id) ? prev : [...prev, record.id]))
            }
          >
            查看契约
          </Button>
          <Button
            type="link"
            disabled={record.status === 'deprecated' || record.status === 'validation_failed'}
            onClick={() => openPublish(record)}
          >
            发布目录
          </Button>
        </Space>
      ),
    },
  ]

  const contractPanels = useMemo(
    () =>
      modules
        .filter((m) => m.contractJson)
        .map((m) => ({
          key: m.id,
          label: `${m.name} @ ${m.version} · variables_contract_json`,
          children: (
            <pre
              style={{
                background: '#0f1419',
                color: '#e6e6e6',
                padding: 16,
                borderRadius: 6,
                fontSize: 12,
                margin: 0,
                overflow: 'auto',
              }}
            >
              {m.contractJson ?? ''}
            </pre>
          ),
        })),
    [modules],
  )

  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      <Card title="注册新模块">
        <Form form={form} layout="inline" style={{ rowGap: 12 }}>
          <Form.Item label="Git 源" name="gitSource" rules={[{ required: true, message: '请填写 Git 源' }]}>
            <AutoComplete
              style={{ width: 320 }}
              options={gitSourceOptions}
              onSelect={onSelectGitSource}
              placeholder="选择已配置的模块源，或手动输入 git URL"
              filterOption={(input, option) =>
                (option?.label as string)?.toLowerCase().includes(input.toLowerCase())
              }
            />
          </Form.Item>
          <Form.Item label="模块路径" name="modulePath" rules={[{ required: true, message: '请填写模块路径' }]}>
            <Input placeholder="modules/rds/mysql" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item label="版本" name="version" rules={[{ required: true, message: '请填写版本' }]}>
            <Input placeholder="v1.0.0" style={{ width: 120 }} />
          </Form.Item>
          <Form.Item label="Provider" name="provider" rules={[{ required: true, message: '请选择 provider' }]}>
            <Select
              style={{ width: 200 }}
              options={providerOptions}
              placeholder="请选择 provider"
            />
          </Form.Item>
          <Form.Item label="显示名" name="displayName" rules={[{ required: true, message: '请填写显示名' }]}>
            <Input placeholder="rds-mysql" style={{ width: 160 }} />
          </Form.Item>
          <Form.Item
            label="团队"
            name="team"
            rules={[{ required: true, message: '请选择团队' }]}
            tooltip="从管理设置 → 后端 → 团队 创建的团队中选择"
          >
            <Select
              style={{ width: 200 }}
              options={teamOptions}
              placeholder="请选择团队"
              notFoundContent="暂无团队（请先在管理设置创建）"
            />
          </Form.Item>
          <Form.Item
            label="Git 凭据"
            name="gitCredentialId"
            tooltip="从管理设置 → 凭据 配置的 Git 凭据中选择；选中模块源后自动带出。公开仓库可留空。"
          >
            <Select
              style={{ width: 220 }}
              allowClear
              options={gitCreds.map((c) => ({ label: c.name, value: c.id }))}
              placeholder="公开仓库可留空"
            />
          </Form.Item>
          <Form.Item>
            <Button type="primary" onClick={handleRegister}>
              注册
            </Button>
          </Form.Item>
        </Form>
      </Card>

      <Card title="已注册模块">
        <Table<Module>
          rowKey="id"
          loading={loading}
          dataSource={modules}
          columns={columns}
          pagination={{ pageSize: 10 }}
          locale={{
            emptyText: <Empty description="暂无注册模块" />,
          }}
        />
      </Card>

      <Card title="模块契约 (variables_contract_json)">
        <Text type="secondary" style={{ display: 'block', marginBottom: 12 }}>
          契约由 <Text code>terraform-config-inspect</Text> 从 <Text code>variables.tf</Text> 提取的纯 scalar 信息（name/type/default/description/sensitive）。
        </Text>
        <Collapse
          activeKey={activeKey}
          onChange={(keys) => setActiveKey(keys as string[])}
          items={contractPanels}
        />
      </Card>

      <Modal
        title={`发布到服务目录 · ${publishTarget?.name ?? ''}`}
        open={publishOpen}
        onOk={handlePublish}
        onCancel={() => {
          setPublishOpen(false)
          publishForm.resetFields()
        }}
        okText="发布"
        cancelText="取消"
        confirmLoading={publishing}
        destroyOnClose
      >
        <Form form={publishForm} layout="vertical">
          <Form.Item label="module_version_id">
            <Input value={publishTarget?.moduleVersionId || ''} disabled />
          </Form.Item>
          <Form.Item
            label="目录显示名"
            name="displayName"
            rules={[{ required: true, message: '请填写显示名' }]}
          >
            <Input placeholder="rds-mysql" />
          </Form.Item>
          <Form.Item label="分类" name="category" rules={[{ required: true }]}>
            <Select options={categoryOptions} />
          </Form.Item>
          <Form.Item label="分层" name="layer" rules={[{ required: true }]}>
            <Select options={layerOptions} />
          </Form.Item>
          <Form.Item
            label="归属团队"
            name="ownerTeamId"
            rules={[{ required: true, message: '请选择团队' }]}
          >
            <Select options={teamOptions} placeholder="请选择团队" />
          </Form.Item>
        </Form>
      </Modal>
    </Space>
  )
}
