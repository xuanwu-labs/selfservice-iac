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
  listCatalogCategories,
  listModuleSources,
  listTeams,
  publishCatalogItem,
  registerModule,
  type CatalogCategoryDef,
  type CatalogLayer,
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
  // W6: credential is NO LONGER a separate field. When the operator picks a
  // module source from the dropdown, the source's attached credential is used
  // automatically (Delegation). For a manually-typed URL, the token fields
  // below appear inline.
  manualTokenUsername?: string
  manualToken?: string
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

// categoryOptions is now fetched dynamically from the backend (catalog_categories
// table) — see ModulesPage component state. The hardcoded list is removed.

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
  // W6: teams / module sources come from the Admin config. The credential is
  // implicit: picking a preset source = using that source's attached
  // credential (the credentialId is read from the source row, NOT a form
  // field). For a manually-typed URL, inline token fields appear.
  const [teams, setTeams] = useState<Team[]>([])
  const [moduleSources, setModuleSources] = useState<ModuleSource[]>([])
  // selectedSource tracks which preset was chosen (for credential lookup).
  // Null = manual URL entry.
  const [selectedSource, setSelectedSource] = useState<ModuleSource | null>(null)
  // W7 dynamic categories: fetched from catalog_categories table (admin-curated).
  // Replaces the hardcoded categoryOptions list.
  const [categories, setCategories] = useState<CatalogCategoryDef[]>([])
  const categoryOptions = categories.map((c) => ({
    value: c.logicalId,
    label: `${c.displayName} (${c.logicalId})`,
  }))

  const teamOptions = teams.map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))

  // gitSourceOptions powers the AutoComplete dropdown. The label shows the
  // source name + access mode (private/public). Selecting sets gitSource AND
  // remembers the source so handleRegister can read its credentialId.
  const gitSourceOptions = moduleSources.map((s) => ({
    label: `${s.name}${s.credentialId ? ' · 私有' : ' · 公开'} — ${s.gitUrl}`,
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
    listTeams().then(setTeams).catch(() => {})
    listModuleSources().then(setModuleSources).catch(() => {})
    listCatalogCategories().then(setCategories).catch(() => {})
  }, [])

  const openPublish = (mod: Module) => {
    setPublishTarget(mod)
    publishForm.setFieldsValue({
      displayName: mod.name,
      category: categories[0]?.logicalId || '',
      layer: 'application',
      ownerTeamId: '',
    })
    setPublishOpen(true)
  }

  // onSelectGitSource: remember the chosen preset so handleRegister can read
  // its credentialId. Also clear any inline token (preset has its own).
  const onSelectGitSource = (value: string, option: any) => {
    const src: ModuleSource | undefined = option?.source
    setSelectedSource(src || null)
    if (src) {
      form.setFieldValue('manualToken', '')
      form.setFieldValue('manualTokenUsername', '')
    }
  }

  // onGitSourceChange: if the user typed a custom URL (not from the dropdown),
  // selectedSource goes null → inline token fields appear.
  const onGitSourceChange = (value: string) => {
    const matched = moduleSources.find((s) => s.gitUrl === value)
    setSelectedSource(matched || null)
  }

  const handleRegister = async () => {
    try {
      const values = await form.validateFields()
      // Determine credential: preset source wins (Delegation); manual URL uses
      // inline token via registerModule's gitCredentialId header mechanism —
      // for manual URLs with a token, we create a transient credential by
      // first saving a module source, but that's heavy. MVP: manual URL with
      // token uses the inline-token header path that registerModule supports
      // via setPendingGitCredentialId — BUT that needs a credential id. So for
      // manual private URLs, we ask the operator to first register the source
      // in Admin → Git 仓库. This is documented in the form tooltip.
      const credId = selectedSource?.credentialId || ''
      if (!credId && values.manualToken) {
        message.warning('手动输入的私有 URL 请先到「管理设置 → Git 仓库」录入源+token，再回到这里下拉选择。')
        return
      }
      const result = await registerModule({
        gitSource: values.gitSource,
        modulePath: values.modulePath,
        version: values.version,
        provider: values.provider,
        name: values.displayName,
        ownerTeamId: values.team,
        gitCredentialId: credId,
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
              style={{ width: 360 }}
              options={gitSourceOptions}
              onSelect={onSelectGitSource}
              onChange={onGitSourceChange}
              placeholder="下拉选择已配置的仓库，或手动输入 git URL"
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
          <Form.Item>
            <Button type="primary" onClick={handleRegister}>
              注册
            </Button>
          </Form.Item>
        </Form>
        {!selectedSource && (
          <div style={{ marginTop: 8 }}>
            <Tag color="orange">手动输入的 URL</Tag>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              如需访问私有仓库，请先到「管理设置 → Git 仓库」录入源+token，再回到这里下拉选择。
            </Typography.Text>
          </div>
        )}
        {selectedSource?.credentialId && (
          <div style={{ marginTop: 8 }}>
            <Tag color="blue">已自动使用仓库凭证</Tag>
            <Typography.Text type="secondary" style={{ fontSize: 12 }}>
              凭据从所选 Git 仓库继承，无需单独配置。
            </Typography.Text>
          </div>
        )}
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
