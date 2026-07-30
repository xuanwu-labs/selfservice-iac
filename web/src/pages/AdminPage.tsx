// AdminPage — unified credential center + backends (W5 redesign).
//
// Design philosophy (Apple HIG):
//   Clarity    — two mental models only: Credentials (密钥) + Backends (配置).
//                No more "State backend / Git credentials / Infra-repo" tabs
//                that each reinvented their own credential illusion.
//   Delegation — every backend picks a credential from the Credentials tab;
//                secrets are entered exactly once, never copy-pasted.
//   Feedback   — every action hits a real Connect-RPC and persists to DB;
//                Test buttons run real probes (git ls-remote / S3 HeadBucket).
//
// See spec/21-管理凭据中心.md + spec/22-管理后端配置.md.

import { useEffect, useState } from 'react'
import {
  Alert,
  AutoComplete,
  Button,
  Card,
  Drawer,
  Form,
  Input,
  Modal,
  Popconfirm,
  Segmented,
  Select,
  Space,
  Switch,
  Table,
  Tabs,
  Tag,
  Typography,
  message,
} from 'antd'
import type { ColumnsType } from 'antd/es/table'
import {
  type Credential,
  type ModuleSource,
  type StateBackend,
  type Team,
  type Workspace,
  createCredential,
  createTeam,
  deleteCredential,
  deleteStateBackend,
  listCredentials,
  listModuleSources,
  listStateBackends,
  listTeams,
  saveModuleSource,
  saveStateBackend,
  saveWorkspace,
  testCredential,
} from '../api'

const { Text, Paragraph } = Typography

// =====================================================================
// Credentials tab
// =====================================================================

type CredKind = 'git' | 'state'

interface CredFormValues {
  name: string
  credentialType: string
  targetHost: string
  username: string
  secret: string
}

export default function AdminPage() {
  return (
    <Tabs
      defaultActiveKey="credentials"
      items={[
        { key: 'credentials', label: '凭据', children: <CredentialsTab /> },
        { key: 'backends', label: '后端', children: <BackendsTab /> },
      ]}
    />
  )
}

// ---------------------------------------------------------------------
// CredentialsTab: the single source of truth for all secrets. Two segments
// (Git | State) filter the table; the same Modal form handles both kinds.
// ---------------------------------------------------------------------
function CredentialsTab() {
  const [kind, setKind] = useState<CredKind>('git')
  const [items, setItems] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)
  const [testing, setTesting] = useState<string | null>(null) // credential id being tested
  const [form] = Form.useForm<CredFormValues>()

  const refresh = () => {
    setLoading(true)
    listCredentials(kind)
      .then((data) => setItems(data))
      .catch((err) => message.error(`加载凭据失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [kind])

  const credTypeOptions =
    kind === 'git'
      ? [
          { label: 'HTTPS Token', value: 'https_token' },
          { label: 'SSH Key', value: 'ssh_key' },
        ]
      : [{ label: 'AK/SK', value: 'aksk' }]

  const handleCreate = async () => {
    try {
      const v = await form.validateFields()
      await createCredential({
        kind,
        name: v.name,
        credentialType: v.credentialType,
        targetHost: v.targetHost,
        username: v.username,
        secret: v.secret,
      })
      message.success(`凭据 ${v.name} 已保存（密文已加密入库）`)
      form.resetFields()
      setModalOpen(false)
      refresh()
    } catch (err: any) {
      // Form validation errors are silent; API errors surface here.
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleTest = async (id: string) => {
    setTesting(id)
    try {
      const r = await testCredential(id)
      if (r.ok) {
        message.success(`连接成功（${r.latencyMs}ms）`)
      } else {
        message.warning(`连接失败：${r.message}`)
      }
    } catch (err: any) {
      message.error(`测试失败：${err?.message ?? err}`)
    } finally {
      setTesting(null)
    }
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteCredential(id)
      message.success('凭据已删除')
      refresh()
    } catch (err: any) {
      message.error(`删除失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<Credential> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: '类型', dataIndex: 'credentialType', key: 'credentialType' },
    { title: '目标', dataIndex: 'targetHost', key: 'targetHost' },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s, r) => (
        <Space size={4}>
          <Tag color={s === 'active' ? 'green' : 'red'}>{s}</Tag>
          {r.hasSecret ? <Tag color="blue">已配置密钥</Tag> : <Tag>未配置</Tag>}
        </Space>
      ),
    },
    {
      title: '最后使用',
      dataIndex: 'lastUsedAt',
      key: 'lastUsedAt',
      render: (v: string) => (v ? new Date(v).toLocaleString() : '—'),
    },
    {
      title: '操作',
      key: 'action',
      width: 160,
      render: (_, r) => (
        <Space size={0}>
          <Button
            type="link"
            size="small"
            loading={testing === r.id}
            onClick={() => handleTest(r.id)}
          >
            测试
          </Button>
          <Popconfirm
            title="删除该凭据？被引用的凭据无法删除。"
            onConfirm={() => handleDelete(r.id)}
            okText="删除"
            cancelText="取消"
          >
            <Button type="link" size="small" danger>
              删除
            </Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

  return (
    <Space direction="vertical" size="middle" style={{ width: '100%' }}>
      <Alert
        type="info"
        showIcon
        message="凭据中心：所有外部访问密钥的唯一录入点"
        description="密钥用 AES-256-GCM 加密入库，明文永不回显。模块注册、State 后端、执行仓库都从这里下拉选择，禁止重复录入。"
      />
      <Space>
        <Segmented
          value={kind}
          onChange={(v) => setKind(v as CredKind)}
          options={[
            { label: 'Git 仓库凭据', value: 'git' },
            { label: 'State 后端凭据', value: 'state' },
          ]}
        />
        <Button type="primary" onClick={() => setModalOpen(true)}>
          添加凭据
        </Button>
      </Space>
      <Table<Credential>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />

      <Modal
        title={`添加 ${kind === 'git' ? 'Git' : 'State'} 凭据`}
        open={modalOpen}
        onOk={handleCreate}
        onCancel={() => {
          form.resetFields()
          setModalOpen(false)
        }}
        okText="保存"
        cancelText="取消"
        destroyOnClose
      >
        <Form form={form} layout="vertical" initialValues={{ credentialType: credTypeOptions[0].value }}>
          <Form.Item label="名称" name="name" rules={[{ required: true, message: '请填写名称' }]}>
            <Input placeholder={kind === 'git' ? 'Gitea 平台 Token' : 'MinIO AK/SK'} />
          </Form.Item>
          <Form.Item label="类型" name="credentialType" rules={[{ required: true }]}>
            <Select options={credTypeOptions} />
          </Form.Item>
          <Form.Item
            label="目标 Host"
            name="targetHost"
            tooltip={kind === 'git' ? 'Git 服务器域名，用于按 URL 自动匹配' : 'S3/MinIO endpoint 主机:端口'}
          >
            <Input placeholder={kind === 'git' ? 'gitea.example.com' : 'minio.example.com:9000'} />
          </Form.Item>
          {kind === 'git' ? (
            <Form.Item label="用户名（可选）" name="username">
              <Input placeholder="oauth2（默认）" />
            </Form.Item>
          ) : (
            <Form.Item
              label="Access Key"
              name="username"
              rules={[{ required: true, message: '请填写 Access Key' }]}
            >
              <Input placeholder="AKIA..." />
            </Form.Item>
          )}
          <Form.Item
            label={kind === 'git' ? 'Token / 密钥' : 'Secret Key'}
            name="secret"
            rules={[{ required: true, message: '请填写密钥' }]}
          >
            <Input.Password placeholder="明文仅本次提交传输，之后不可读" />
          </Form.Item>
        </Form>
      </Modal>
    </Space>
  )
}

// =====================================================================
// Backends tab — State backends, Infra Repo, Module Sources, Teams
// =====================================================================

function BackendsTab() {
  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      <StateBackendSection />
      <InfraRepoSection />
      <ModuleSourceSection />
      <TeamSection />
    </Space>
  )
}

// ---- State backends ----
function StateBackendSection() {
  const [items, setItems] = useState<StateBackend[]>([])
  const [creds, setCreds] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editing, setEditing] = useState<StateBackend | null>(null)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    Promise.all([listStateBackends(), listCredentials('state')])
      .then(([backs, cs]) => {
        setItems(backs)
        setCreds(cs)
      })
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [])

  const openAdd = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({ kind: 's3', accessStyle: 'oidc', encrypt: true, isDefault: false })
    setDrawerOpen(true)
  }

  const openEdit = (r: StateBackend) => {
    setEditing(r)
    form.setFieldsValue({
      ...r,
      credentialId: r.credentialId || undefined,
    })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      await saveStateBackend({
        id: editing?.id,
        name: v.name,
        kind: v.kind,
        bucket: v.bucket,
        region: v.region ?? '',
        endpoint: v.endpoint ?? '',
        accessStyle: v.accessStyle ?? 'oidc',
        credentialId: v.accessStyle === 'aksk' ? v.credentialId : '',
        isDefault: !!v.isDefault,
        encrypt: v.encrypt ?? true,
        lockTable: v.lockTable ?? '',
      })
      message.success('State 后端已保存')
      setDrawerOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteStateBackend(id)
      message.success('已删除')
      refresh()
    } catch (err: any) {
      message.error(`删除失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<StateBackend> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: '类型', dataIndex: 'kind', key: 'kind', render: (k) => <Tag color="blue">{k}</Tag> },
    { title: 'Bucket', dataIndex: 'bucket', key: 'bucket' },
    { title: 'Endpoint', dataIndex: 'endpoint', key: 'endpoint' },
    {
      title: '认证',
      dataIndex: 'accessStyle',
      key: 'accessStyle',
      render: (s, r) => (
        <Space direction="vertical" size={0}>
          <Tag color={s === 'aksk' ? 'orange' : 'green'}>{s}</Tag>
          {r.credentialName ? <Text type="secondary">{r.credentialName}</Text> : null}
        </Space>
      ),
    },
    {
      title: '默认',
      dataIndex: 'isDefault',
      key: 'isDefault',
      render: (v) => (v ? <Tag color="green">默认</Tag> : null),
    },
    {
      title: '操作',
      key: 'action',
      width: 140,
      render: (_, r) => (
        <Space size={0}>
          <Button type="link" size="small" onClick={() => openEdit(r)}>
            编辑
          </Button>
          {!r.isDefault && (
            <Popconfirm
              title="删除该 State 后端？"
              onConfirm={() => handleDelete(r.id)}
              okText="删除"
              cancelText="取消"
            >
              <Button type="link" size="small" danger>
                删除
              </Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ]

  // Watch accessStyle to disable the credential select for oidc/anonymous
  // (Apple HIG: don't ask irrelevant questions).
  const accessStyle = Form.useWatch('accessStyle', form)

  return (
    <Card
      title="State 后端（远程 backend）"
      size="small"
      extra={
        <Button type="primary" size="small" onClick={openAdd}>
          添加
        </Button>
      }
    >
      <Table<StateBackend>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title={editing ? '编辑 State 后端' : '添加 State 后端'}
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        width={420}
        extra={
          <Space>
            <Button onClick={() => setDrawerOpen(false)}>取消</Button>
            <Button type="primary" onClick={handleSave}>
              保存
            </Button>
          </Space>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item label="名称" name="name" rules={[{ required: true }]}>
            <Input placeholder="default-s3" />
          </Form.Item>
          <Form.Item label="类型" name="kind" rules={[{ required: true }]}>
            <Select
              options={[
                { label: 'S3 (含 MinIO/OSS)', value: 's3' },
                { label: 'OSS', value: 'oss' },
                { label: 'Local', value: 'local' },
              ]}
            />
          </Form.Item>
          <Form.Item label="Bucket" name="bucket" rules={[{ required: true }]}>
            <Input placeholder="tm-state" />
          </Form.Item>
          <Form.Item label="Region" name="region">
            <Input placeholder="cn-hangzhou（可空）" />
          </Form.Item>
          <Form.Item label="Endpoint" name="endpoint">
            <Input placeholder="http://minio:9000（可空）" />
          </Form.Item>
          <Form.Item label="认证方式" name="accessStyle">
            <Select
              options={[
                { label: 'OIDC（推荐，无长期凭据）', value: 'oidc' },
                { label: 'AK/SK（需选凭据）', value: 'aksk' },
                { label: '匿名（公开 bucket）', value: 'anonymous' },
              ]}
            />
          </Form.Item>
          <Form.Item label="凭据" name="credentialId">
            <Select
              allowClear
              disabled={accessStyle !== 'aksk'}
              placeholder={accessStyle === 'aksk' ? '选择 State 凭据' : '该认证方式不需要凭据'}
              options={creds.map((c) => ({ label: c.name, value: c.id }))}
            />
          </Form.Item>
          <Form.Item label="锁表 (DynamoDB/OSS)" name="lockTable">
            <Input placeholder="（可空）" />
          </Form.Item>
          <Form.Item label="加密" name="encrypt" valuePropName="checked">
            <Switch />
          </Form.Item>
          <Form.Item label="设为默认" name="isDefault" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </Card>
  )
}

// ---- Infra repo (workspace) ----
function InfraRepoSection() {
  const [ws, setWs] = useState<Workspace | null>(null)
  const [creds, setCreds] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    // Workspace is a singleton upsert; listStateBackends is unrelated — we
    // don't have a ListWorkspaces RPC in MVP. Instead, prefill defaults and
    // let the operator save. Credentials still load for the select.
    listCredentials('git')
      .then((cs) => {
        setCreds(cs)
        // Prefill with sensible defaults; if a workspace already exists the
        // SaveWorkspace response will overwrite these on next save.
        form.setFieldsValue({
          name: 'infra',
          remoteUrl: 'http://<intranet-host>:3180/aether/aether-infra.git',
          defaultBranch: 'main',
        })
      })
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [])

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      setSaving(true)
      const saved = await saveWorkspace({
        name: v.name || 'infra',
        remoteUrl: v.remoteUrl,
        defaultBranch: v.defaultBranch || 'main',
        credentialId: v.credentialId,
      })
      setWs(saved)
      message.success('执行仓库配置已保存')
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    } finally {
      setSaving(false)
    }
  }

  return (
    <Card title="执行仓库（Infra Repo）" size="small" loading={loading}>
      <Paragraph type="secondary" style={{ marginBottom: 12 }}>
        平台把生成的 HCL 推送回这个仓库。改地址后选好凭据即可，不再依赖 env 变量。
      </Paragraph>
      <Form form={form} layout="vertical">
        <Form.Item label="逻辑名称" name="name">
          <Input placeholder="infra" />
        </Form.Item>
        <Form.Item label="Git URL" name="remoteUrl" rules={[{ required: true }]}>
          <Input placeholder="https://gitea.example.com/aether/aether-infra.git" />
        </Form.Item>
        <Form.Item label="默认分支" name="defaultBranch">
          <Input placeholder="main" />
        </Form.Item>
        <Form.Item label="Git 凭据" name="credentialId">
          <Select
            allowClear
            placeholder="公开仓库无需凭据"
            options={creds.map((c) => ({ label: c.name, value: c.id }))}
          />
        </Form.Item>
        <Button type="primary" loading={saving} onClick={handleSave}>
          保存
        </Button>
        {ws && (
          <Text type="secondary" style={{ marginLeft: 12 }}>
            已保存：{ws.remoteUrl}
          </Text>
        )}
      </Form>
    </Card>
  )
}

// ---- Module sources ----
function ModuleSourceSection() {
  const [items, setItems] = useState<ModuleSource[]>([])
  const [creds, setCreds] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editing, setEditing] = useState<ModuleSource | null>(null)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    Promise.all([listModuleSources(), listCredentials('git')])
      .then(([srcs, cs]) => {
        setItems(srcs)
        setCreds(cs)
      })
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [])

  const openAdd = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({ defaultBranch: 'main', isDefault: false })
    setDrawerOpen(true)
  }

  const openEdit = (r: ModuleSource) => {
    setEditing(r)
    form.setFieldsValue({ ...r, credentialId: r.credentialId || undefined })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      await saveModuleSource({
        id: editing?.id,
        name: v.name,
        gitUrl: v.gitUrl,
        defaultBranch: v.defaultBranch || 'main',
        credentialId: v.credentialId,
        isDefault: !!v.isDefault,
      })
      message.success('模块源已保存')
      setDrawerOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<ModuleSource> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: 'Git URL', dataIndex: 'gitUrl', key: 'gitUrl', ellipsis: true },
    { title: '分支', dataIndex: 'defaultBranch', key: 'defaultBranch' },
    {
      title: '凭据',
      dataIndex: 'credentialName',
      key: 'credentialName',
      render: (v) => (v ? <Tag color="blue">{v}</Tag> : <Tag>公开</Tag>),
    },
    {
      title: '默认',
      dataIndex: 'isDefault',
      key: 'isDefault',
      render: (v) => (v ? <Tag color="green">默认</Tag> : null),
    },
    {
      title: '操作',
      key: 'action',
      width: 80,
      render: (_, r) => (
        <Button type="link" size="small" onClick={() => openEdit(r)}>
          编辑
        </Button>
      ),
    },
  ]

  return (
    <Card
      title="模块源仓库"
      size="small"
      extra={
        <Button type="primary" size="small" onClick={openAdd}>
          添加
        </Button>
      }
    >
      <Paragraph type="secondary" style={{ marginBottom: 12 }}>
        模块注册页会下拉这些预设源；选中后凭据自动带出，无需重复粘贴 token。
      </Paragraph>
      <Table<ModuleSource>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title={editing ? '编辑模块源' : '添加模块源'}
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        width={420}
        extra={
          <Space>
            <Button onClick={() => setDrawerOpen(false)}>取消</Button>
            <Button type="primary" onClick={handleSave}>
              保存
            </Button>
          </Space>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item label="名称" name="name" rules={[{ required: true }]}>
            <Input placeholder="原子层主仓库" />
          </Form.Item>
          <Form.Item label="Git URL" name="gitUrl" rules={[{ required: true }]}>
            <Input placeholder="https://github.com/org/tf-modules.git" />
          </Form.Item>
          <Form.Item label="默认分支" name="defaultBranch">
            <Input placeholder="main" />
          </Form.Item>
          <Form.Item label="Git 凭据" name="credentialId">
            <Select
              allowClear
              placeholder="公开仓库无需凭据"
              options={creds.map((c) => ({ label: c.name, value: c.id }))}
            />
          </Form.Item>
          <Form.Item label="设为默认（模块注册页预选）" name="isDefault" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </Card>
  )
}

// ---- Teams ----
function TeamSection() {
  const [items, setItems] = useState<Team[]>([])
  const [loading, setLoading] = useState(false)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    listTeams()
      .then(setItems)
      .catch((err) => message.error(`加载团队失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }

  useEffect(refresh, [])

  const handleCreate = async () => {
    try {
      const v = await form.validateFields()
      await createTeam({ name: v.name, slug: v.slug, kind: v.kind })
      message.success(`团队 ${v.name} 已创建`)
      form.resetFields()
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`创建失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<Team> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: 'Slug', dataIndex: 'slug', key: 'slug' },
    {
      title: '类型',
      dataIndex: 'kind',
      key: 'kind',
      render: (k) => <Tag color={k === 'platform' ? 'purple' : 'cyan'}>{k}</Tag>,
    },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s) => <Tag color={s === 'active' ? 'green' : 'red'}>{s}</Tag>,
    },
  ]

  return (
    <Card title="团队" size="small">
      <Form form={form} layout="inline" style={{ marginBottom: 12 }}>
        <Form.Item label="名称" name="name" rules={[{ required: true }]}>
          <Input placeholder="数据团队" style={{ width: 160 }} />
        </Form.Item>
        <Form.Item label="Slug" name="slug" rules={[{ required: true }]}>
          <Input placeholder="data" style={{ width: 120 }} />
        </Form.Item>
        <Form.Item label="类型" name="kind" initialValue="business">
          <Select
            style={{ width: 130 }}
            options={[
              { label: '平台', value: 'platform' },
              { label: 'DBA', value: 'dba' },
              { label: '中间件', value: 'middleware' },
              { label: '业务', value: 'business' },
            ]}
          />
        </Form.Item>
        <Form.Item>
          <Button type="primary" onClick={handleCreate}>
            创建团队
          </Button>
        </Form.Item>
      </Form>
      <Table<Team>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
    </Card>
  )
}
