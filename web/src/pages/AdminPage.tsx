// AdminPage — three-tab model (W6 redesign).
//
// Apple HIG mental models (one per Tab):
//   1. Git 仓库   — "where my modules live" (URL + access, recorded together)
//   2. 云账号     — "which cloud accounts the platform manages" (D23)
//   3. 后端       — infrastructure config (State backends + infra-repo)
//
// Credentials are IMPLICIT: when the operator records a token/AK in a Git
// repo or cloud account form, the backend auto-creates an encrypted row in
// the credentials table and links it. The user never sees the word "credential".
//
// See spec/admin-git-sources + spec/cloud-account-grants (this change).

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
  Radio,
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
  type CloudAccount,
  type CatalogCategoryDef,
  type ModuleSource,
  type StateBackend,
  type Team,
  type TeamCloudGrant,
  type Credential,
  type Workspace,
  createTeam,
  deleteCatalogCategory,
  deleteCloudAccount,
  deleteCredential,
  deleteStateBackend,
  deleteTeamGrant,
  listCloudAccounts,
  listCatalogCategories,
  listCredentials,
  listModuleSources,
  listStateBackends,
  listTeamGrants,
  listTeams,
  saveCloudAccount,
  saveCatalogCategory,
  saveModuleSource,
  saveStateBackend,
  saveTeamGrant,
  saveWorkspace,
  getWorkspace,
  deleteModuleSource,
  testCredential,
} from '../api'

const { Text, Paragraph } = Typography

export default function AdminPage() {
  return (
    <Tabs
      defaultActiveKey="git"
      items={[
        { key: 'git', label: 'Git 仓库', children: <GitReposTab /> },
        { key: 'cloud', label: '云账号', children: <CloudAccountsTab /> },
        { key: 'backends', label: '后端', children: <BackendsTab /> },
      ]}
    />
  )
}

// =====================================================================
// Tab 1: Git 仓库 (URL + access recorded together — no separate credential step)
// =====================================================================
function GitReposTab() {
  const [items, setItems] = useState<ModuleSource[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editing, setEditing] = useState<ModuleSource | null>(null)
  const [form] = Form.useForm<any>()
  // accessMode drives whether the token fields show (Radio: public/private).
  const accessMode = Form.useWatch('accessMode', form)

  const refresh = () => {
    setLoading(true)
    listModuleSources()
      .then(setItems)
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  const openAdd = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({ defaultBranch: 'main', accessMode: 'public', isDefault: false })
    setDrawerOpen(true)
  }
  const openEdit = (r: ModuleSource) => {
    setEditing(r)
    // Infer accessMode from whether a credential is attached.
    form.setFieldsValue({
      ...r,
      accessMode: r.credentialId ? 'private' : 'public',
      token: '', // never prefill; backend preserves existing when empty
      tokenUsername: 'oauth2',
    })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      const mode = v.accessMode
      await saveModuleSource({
        id: editing?.id,
        name: v.name,
        gitUrl: v.gitUrl,
        defaultBranch: v.defaultBranch || 'main',
        // HTTPS: token + username; SSH: sshKey (passed as token for now —
        // backend creates credentials kind=git credential_type=https_token.
        // SSH key support: Phase 2 will add credential_type=ssh_key to the
        // SaveModuleSource proto; for now both use the token field).
        tokenUsername: mode === 'https' ? (v.tokenUsername || 'oauth2') : mode === 'ssh' ? 'git' : '',
        token: mode === 'https' ? (v.token || '') : mode === 'ssh' ? (v.sshKey || '') : '',
        isDefault: !!v.isDefault,
      })
      message.success('Git 仓库已保存')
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
      title: '访问',
      key: 'access',
      render: (_, r) => {
        if (!r.credentialId) return <Tag>公开</Tag>
        return <Tag color="blue">私有 · 已配凭证</Tag>
      },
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
      width: 120,
      render: (_, r) => (
        <Space size={0}>
          <Button type="link" size="small" onClick={() => openEdit(r)}>
            编辑
          </Button>
          <Popconfirm
            title="删除该 Git 仓库？"
            description="关联的凭据不会被删除（可到后端 State 凭据清理）。"
            onConfirm={() => deleteModuleSource(r.id).then(refresh).catch((err) => message.error(`删除失败：${err?.message ?? err}`))}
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
        message="Git 仓库 = URL + 访问凭证，一次录好"
        description="模块注册页会下拉这些仓库；选中即等于选好凭证，无需再填 token。密钥用 AES-GCM 加密入库，明文永不回显。"
      />
      <Button type="primary" onClick={openAdd}>
        添加 Git 仓库
      </Button>
      <Table<ModuleSource>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title={editing ? '编辑 Git 仓库' : '添加 Git 仓库'}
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
            <Input
              placeholder={accessMode === 'ssh'
                ? 'git@github.com:org/modules.git'
                : 'https://git.example.com/org/modules.git'}
            />
          </Form.Item>
          {accessMode === 'ssh' && (
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 12 }}
              message="SSH 模式：URL 必须是 git@ 格式"
              description="HTTPS URL (https://...) 和 SSH URL (git@...) 是不同的协议。SSH 模式请填写 git@host:org/repo.git 格式。"
            />
          )}
          <Form.Item label="默认分支" name="defaultBranch">
            <Input placeholder="main" />
          </Form.Item>
          <Form.Item label="访问方式" name="accessMode">
            <Radio.Group>
              <Radio value="public">公开仓库（无需凭证）</Radio>
              <Radio value="https">HTTPS 私有（用户名 + Token）</Radio>
              <Radio value="ssh">SSH 私有（SSH Key）</Radio>
            </Radio.Group>
          </Form.Item>
          {accessMode === 'https' && (
            <>
              <Form.Item label="用户名（可选）" name="tokenUsername">
                <Input placeholder="oauth2（GitHub/Gitea 默认）或你的 Git 用户名" />
              </Form.Item>
              <Form.Item
                label={editing ? '新 Access Token（留空保留原值）' : 'Access Token'}
                name="token"
                rules={editing ? [] : [{ required: true, message: '请填写 access token' }]}
                extra="GitHub: Personal Access Token | Gitea: Application Token | 自建 Git: 也可填密码"
              >
                <Input.Password placeholder="ghp_xxxx（GitHub PAT）或 token 字符串" />
              </Form.Item>
            </>
          )}
          {accessMode === 'ssh' && (
            <>
              <Typography.Text type="secondary" style={{ fontSize: 12, display: 'block', marginBottom: 8 }}>
                Git URL 格式：<Typography.Text code>git@github.com:org/repo.git</Typography.Text>
              </Typography.Text>
              <Form.Item
                label={editing ? '新 SSH Key（留空保留原值）' : 'SSH 私钥（PEM 格式）'}
                name="sshKey"
                rules={editing ? [] : [{ required: true, message: '请粘贴 SSH 私钥' }]}
              >
                <Input.TextArea rows={5} placeholder="-----BEGIN OPENSSH PRIVATE KEY-----&#10;..." />
              </Form.Item>
            </>
          )}
          <Form.Item label="设为默认（模块注册页预选）" name="isDefault" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </Space>
  )
}

// =====================================================================
// Tab 2: 云账号 (D23 — cloud_accounts + team_cloud_grants)
// =====================================================================
function CloudAccountsTab() {
  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      <CloudAccountSection />
      <TeamGrantSection />
    </Space>
  )
}

function CloudAccountSection() {
  const [items, setItems] = useState<CloudAccount[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [editing, setEditing] = useState<CloudAccount | null>(null)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    listCloudAccounts()
      .then(setItems)
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  const openAdd = () => {
    setEditing(null)
    form.resetFields()
    form.setFieldsValue({ provider: 'aliyun', defaultRegion: 'cn-hangzhou' })
    setDrawerOpen(true)
  }
  const openEdit = (r: CloudAccount) => {
    setEditing(r)
    form.setFieldsValue({
      ...r,
      bootstrapAccessKey: '',
      bootstrapSecretKey: '',
    })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      await saveCloudAccount({
        id: editing?.id,
        provider: v.provider,
        accountId: v.accountId,
        name: v.name,
        alias: v.alias,
        displayName: v.displayName,
        defaultRegion: v.defaultRegion,
        // On edit with empty AK/SK, backend preserves existing bootstrap cred.
        bootstrapAccessKey: v.bootstrapAccessKey,
        bootstrapSecretKey: v.bootstrapSecretKey,
      })
      message.success('云账号已保存')
      setDrawerOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteCloudAccount(id)
      message.success('已删除')
      refresh()
    } catch (err: any) {
      message.error(`删除失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<CloudAccount> = [
    {
      title: 'Provider',
      dataIndex: 'provider',
      key: 'provider',
      render: (p) => <Tag color="purple">{p}</Tag>,
    },
    { title: '账号 ID', dataIndex: 'accountId', key: 'accountId' },
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: '默认 Region', dataIndex: 'defaultRegion', key: 'defaultRegion' },
    {
      title: 'Bootstrap AK',
      key: 'bootstrap',
      render: (_, r) =>
        r.hasBootstrapCredential ? (
          <Tag color="green">已配置</Tag>
        ) : (
          <Tag color="orange">未配置</Tag>
        ),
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
          <Popconfirm
            title="删除该云账号？团队授权会一并清理。"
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
    <Card
      title="云账号"
      size="small"
      extra={
        <Button type="primary" size="small" onClick={openAdd}>
          添加
        </Button>
      }
    >
      <Paragraph type="secondary" style={{ marginBottom: 12 }}>
        平台级 Bootstrap AK/SK（D23 第一层），用于 IAM/账单/角色配置。Executor 执行走 OIDC 短期凭据（Phase 2）。
      </Paragraph>
      <Table<CloudAccount>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title={editing ? '编辑云账号' : '添加云账号'}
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
          <Form.Item label="Provider" name="provider" rules={[{ required: true }]}>
            <Select
              options={[
                { label: 'Alicloud (aliyun)', value: 'aliyun' },
                { label: 'AWS', value: 'aws' },
                { label: 'Azure', value: 'azure' },
                { label: 'GCP', value: 'gcp' },
              ]}
            />
          </Form.Item>
          <Form.Item label="账号 ID" name="accountId" rules={[{ required: true }]}>
            <Input placeholder="云原生账号 ID" />
          </Form.Item>
          <Form.Item label="名称" name="name" rules={[{ required: true }]}>
            <Input placeholder="alicloud-prod" />
          </Form.Item>
          <Form.Item label="别名" name="alias">
            <Input placeholder="（可选）" />
          </Form.Item>
          <Form.Item label="显示名" name="displayName">
            <Input placeholder="Alicloud 生产账号" />
          </Form.Item>
          <Form.Item label="默认 Region" name="defaultRegion">
            <Input placeholder="cn-hangzhou" />
          </Form.Item>
          <Form.Item
            label={editing ? 'Bootstrap Access Key（留空保留原值）' : 'Bootstrap Access Key'}
            name="bootstrapAccessKey"
            rules={editing ? [] : [{ required: true, message: '请填写 Access Key' }]}
          >
            <Input placeholder="LTAI..." />
          </Form.Item>
          <Form.Item
            label={editing ? 'Bootstrap Secret Key（留空保留原值）' : 'Bootstrap Secret Key'}
            name="bootstrapSecretKey"
            rules={editing ? [] : [{ required: true, message: '请填写 Secret Key' }]}
          >
            <Input.Password placeholder="明文仅本次提交传输" />
          </Form.Item>
        </Form>
      </Drawer>
    </Card>
  )
}

function TeamGrantSection() {
  const [items, setItems] = useState<TeamCloudGrant[]>([])
  const [teams, setTeams] = useState<Team[]>([])
  const [cloudAccounts, setCloudAccounts] = useState<CloudAccount[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    Promise.all([listTeamGrants(), listTeams(), listCloudAccounts()])
      .then(([grants, ts, cas]) => {
        setItems(grants)
        setTeams(ts)
        setCloudAccounts(cas)
      })
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  const openAdd = () => {
    form.resetFields()
    form.setFieldsValue({ enabled: true })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      await saveTeamGrant({
        teamId: v.teamId,
        cloudAccountId: v.cloudAccountId,
        allowedLayers: v.allowedLayers || [],
        envScope: v.envScope || [],
        enabled: v.enabled ?? true,
      })
      message.success('授权已保存')
      setDrawerOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteTeamGrant(id)
      message.success('已撤销授权')
      refresh()
    } catch (err: any) {
      message.error(`撤销失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<TeamCloudGrant> = [
    { title: '团队', dataIndex: 'teamName', key: 'teamName' },
    { title: '云账号', dataIndex: 'cloudAccountName', key: 'cloudAccountName' },
    {
      title: '允许层',
      key: 'layers',
      render: (_, r) => (r.allowedLayers.length ? r.allowedLayers.map((l) => <Tag key={l}>{l}</Tag>) : <Tag>全部</Tag>),
    },
    {
      title: '允许环境',
      key: 'env',
      render: (_, r) => (r.envScope.length ? r.envScope.map((e) => <Tag key={e}>{e}</Tag>) : <Tag>全部</Tag>),
    },
    {
      title: '状态',
      key: 'enabled',
      render: (_, r) => (r.enabled ? <Tag color="green">启用</Tag> : <Tag>禁用</Tag>),
    },
    {
      title: '操作',
      key: 'action',
      width: 80,
      render: (_, r) => (
        <Popconfirm
          title="撤销该授权？"
          onConfirm={() => handleDelete(r.id)}
          okText="撤销"
          cancelText="取消"
        >
          <Button type="link" size="small" danger>
            撤销
          </Button>
        </Popconfirm>
      ),
    },
  ]

  return (
    <Card
      title="团队 ↔ 云账号授权（D23）"
      size="small"
      extra={
        <Button type="primary" size="small" onClick={openAdd}>
          授权
        </Button>
      }
    >
      <Paragraph type="secondary" style={{ marginBottom: 12 }}>
        声明"哪个团队可在哪个云账号下申请资源"。申请页"目标云账号"下拉只列已授权的。MVP 空=全部允许（不强制）。
      </Paragraph>
      <Table<TeamCloudGrant>
        rowKey="id"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title="授权团队使用云账号"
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
          <Form.Item label="团队" name="teamId" rules={[{ required: true }]}>
            <Select
              options={teams.map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))}
              placeholder="选择团队"
            />
          </Form.Item>
          <Form.Item label="云账号" name="cloudAccountId" rules={[{ required: true }]}>
            <Select
              options={cloudAccounts.map((c) => ({ label: `${c.name} (${c.provider})`, value: c.id }))}
              placeholder="选择云账号"
            />
          </Form.Item>
          <Form.Item label="允许层（空=全部）" name="allowedLayers">
            <Select
              mode="multiple"
              allowClear
              options={[
                { label: '全局层', value: 'global' },
                { label: '中间件层', value: 'middleware' },
                { label: '应用层', value: 'application' },
              ]}
            />
          </Form.Item>
          <Form.Item label="允许环境（空=全部）" name="envScope">
            <Select
              mode="multiple"
              allowClear
              options={[
                { label: 'dev', value: 'dev' },
                { label: 'staging', value: 'staging' },
                { label: 'prod', value: 'prod' },
              ]}
            />
          </Form.Item>
          <Form.Item label="启用" name="enabled" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
    </Card>
  )
}

// =====================================================================
// Tab 3: 后端 (State backends + infra-repo + teams + state credentials)
// =====================================================================
function BackendsTab() {
  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      <StateBackendSection />
      <InfraRepoSection />
      <CatalogCategorySection />
      <TeamSection />
    </Space>
  )
}

// Catalog category management (dynamic taxonomy).
function CatalogCategorySection() {
  const [items, setItems] = useState<CatalogCategoryDef[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    listCatalogCategories()
      .then(setItems)
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  const openAdd = () => {
    form.resetFields()
    form.setFieldsValue({ sortOrder: items.length + 1 })
    setDrawerOpen(true)
  }

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      await saveCatalogCategory({
        logicalId: v.logicalId,
        displayName: v.displayName,
        sortOrder: v.sortOrder || 0,
        notes: v.notes || '',
      })
      message.success('分类已保存')
      setDrawerOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleDelete = async (id: string) => {
    try {
      await deleteCatalogCategory(id)
      message.success('分类已删除')
      refresh()
    } catch (err: any) {
      message.error(`删除失败：${err?.message ?? err}`)
    }
  }

  const columns: ColumnsType<CatalogCategoryDef> = [
    { title: 'Slug', dataIndex: 'logicalId', key: 'logicalId' },
    { title: '显示名', dataIndex: 'displayName', key: 'displayName' },
    { title: '排序', dataIndex: 'sortOrder', key: 'sortOrder' },
    { title: '备注', dataIndex: 'notes', key: 'notes', ellipsis: true },
    {
      title: '操作',
      key: 'action',
      width: 80,
      render: (_, r) => (
        <Popconfirm
          title="删除该分类？被引用的分类无法删除。"
          onConfirm={() => handleDelete(r.logicalId)}
          okText="删除"
          cancelText="取消"
        >
          <Button type="link" size="small" danger>删除</Button>
        </Popconfirm>
      ),
    },
  ]

  return (
    <Card
      title="目录分类（动态）"
      size="small"
      extra={<Button type="primary" size="small" onClick={openAdd}>添加</Button>}
    >
      <Paragraph type="secondary" style={{ marginBottom: 12, fontSize: 12 }}>
        Admin 维护的分类列表，发布模块到目录时下拉选择。删除被引用的分类会被拒绝。
      </Paragraph>
      <Table<CatalogCategoryDef>
        rowKey="logicalId"
        size="small"
        loading={loading}
        dataSource={items}
        columns={columns}
        pagination={false}
      />
      <Drawer
        title="添加分类"
        open={drawerOpen}
        onClose={() => setDrawerOpen(false)}
        width={380}
        extra={
          <Space>
            <Button onClick={() => setDrawerOpen(false)}>取消</Button>
            <Button type="primary" onClick={handleSave}>保存</Button>
          </Space>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item label="Slug（英文标识）" name="logicalId" rules={[{ required: true, pattern: /^[a-z][a-z0-9-]*$/, message: '小写字母+数字+横线' }]}>
            <Input placeholder="security" />
          </Form.Item>
          <Form.Item label="显示名" name="displayName" rules={[{ required: true }]}>
            <Input placeholder="安全" />
          </Form.Item>
          <Form.Item label="排序（数字越小越靠前）" name="sortOrder">
            <Input type="number" placeholder="6" />
          </Form.Item>
          <Form.Item label="备注" name="notes">
            <Input placeholder="KMS / WAF / Security Group" />
          </Form.Item>
        </Form>
      </Drawer>
    </Card>
  )
}

// State backends — credential managed via modal inside this section.
function StateBackendSection() {
  const [items, setItems] = useState<StateBackend[]>([])
  const [creds, setCreds] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [drawerOpen, setDrawerOpen] = useState(false)
  const [credModalOpen, setCredModalOpen] = useState(false)
  const [editing, setEditing] = useState<StateBackend | null>(null)
  const [testing, setTesting] = useState<string | null>(null)
  const [form] = Form.useForm<any>()
  const [credForm] = Form.useForm<any>()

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
    form.setFieldsValue({ kind: 's3', accessStyle: 'aksk', encrypt: true, isDefault: false })
    setDrawerOpen(true)
  }
  const openEdit = (r: StateBackend) => {
    setEditing(r)
    form.setFieldsValue({ ...r, credentialId: r.credentialId || undefined })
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
        accessStyle: v.accessStyle ?? 'aksk',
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

  const handleAddCred = async () => {
    try {
      const v = await credForm.validateFields()
      const { createCredential } = await import('../api')
      await createCredential({
        kind: 'state',
        name: v.name,
        credentialType: 'aksk',
        targetHost: v.targetHost,
        username: v.username,
        secret: v.secret,
      })
      message.success('State 凭据已保存')
      credForm.resetFields()
      setCredModalOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleTestCred = async (id: string) => {
    setTesting(id)
    try {
      const r = await testCredential(id)
      if (r.ok) message.success(`连接成功（${r.latencyMs}ms）`)
      else message.warning(`连接失败：${r.message}`)
    } catch (err: any) {
      message.error(`测试失败：${err?.message ?? err}`)
    } finally {
      setTesting(null)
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
      width: 180,
      render: (_, r) => (
        <Space size={0}>
          <Button type="link" size="small" onClick={() => openEdit(r)}>
            编辑
          </Button>
          <Button type="link" size="small" onClick={() => setCredModalOpen(true)}>
            凭据管理
          </Button>
          {!r.isDefault && (
            <Popconfirm
              title="删除该 State 后端？"
              onConfirm={() => deleteStateBackend(r.id).then(refresh)}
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

  const accessStyle = Form.useWatch('accessStyle', form)
  const backendKind = Form.useWatch('kind', form)
  const needsLockTable = backendKind === 's3' || backendKind === 'oss'

  const credColumns: ColumnsType<Credential> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: '目标', dataIndex: 'targetHost', key: 'targetHost' },
    {
      title: '状态',
      key: 'status',
      render: (_, r) => (
        <Space size={4}>
          <Tag color={r.status === 'active' ? 'green' : 'red'}>{r.status}</Tag>
          {r.hasSecret ? <Tag color="blue">已配置</Tag> : <Tag>未配置</Tag>}
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'action',
      width: 140,
      render: (_, r) => (
        <Space size={0}>
          <Button type="link" size="small" loading={testing === r.id} onClick={() => handleTestCred(r.id)}>
            测试
          </Button>
          <Popconfirm
            title="删除该凭据？"
            onConfirm={() => deleteCredential(r.id).then(refresh)}
            okText="删除"
            cancelText="取消"
          >
            <Button type="link" size="small" danger>删除</Button>
          </Popconfirm>
        </Space>
      ),
    },
  ]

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
            <Button type="primary" onClick={handleSave}>保存</Button>
          </Space>
        }
      >
        <Form form={form} layout="vertical">
          <Form.Item label="名称" name="name" rules={[{ required: true }]}>
            <Input placeholder="default-s3" />
          </Form.Item>
          <Form.Item label="后端类型" name="kind" rules={[{ required: true }]}
            tooltip="选择对象存储服务商。不同厂商的 backend HCL 格式不同。">
            <Select
              options={[
                { label: 'S3 — AWS / MinIO（S3 兼容）', value: 's3' },
                { label: 'OSS — 阿里云对象存储', value: 'oss' },
                { label: 'COS — 腾讯云对象存储', value: 'cos' },
                { label: 'Local — 本地文件（仅开发测试）', value: 'local' },
              ]}
            />
          </Form.Item>
          <Form.Item label="Bucket / 容器名" name="bucket" rules={[{ required: true }]}>
            <Input placeholder="tm-state" />
          </Form.Item>
          <Form.Item label="Region / 区域" name="region"
            tooltip="对象存储所在区域。MinIO 可留空。">
            <Input placeholder="cn-hangzhou / us-east-1（MinIO 可空）" />
          </Form.Item>
          <Form.Item label="Endpoint / 自定义端点" name="endpoint"
            tooltip="MinIO 或自建对象存储的地址。AWS/OSS/COS 原生可留空。">
            <Input placeholder="http://<intranet-host>:9900（MinIO/自建可填）" />
          </Form.Item>
          {needsLockTable && (
            <Form.Item
              label={backendKind === 'oss' ? '锁表 / TableStore 端点' : '锁表 / DynamoDB 表名'}
              name="lockTable"
              tooltip={backendKind === 'oss'
                ? '阿里云 OSS 用 TableStore (OTS) 做 state locking。填 OTS 实例的 endpoint URL，如 https://my-ots.cn-hangzhou.ots.aliyuncs.com'
                : 'AWS S3 用 DynamoDB 做 state locking。填 DynamoDB 表名，如 terraform-locks'}
            >
              <Input placeholder={backendKind === 'oss'
                ? 'https://my-ots.cn-hangzhou.ots.aliyuncs.com'
                : 'terraform-locks'} />
            </Form.Item>
          )}
          <Form.Item label="认证方式" name="accessStyle"
            tooltip="如何访问对象存储。AK/SK 适用于 MinIO/OSS/COS/S3。
OIDC 是 2025 业界推荐的零长期凭据方式（Phase 2）。
匿名仅用于公开只读 bucket（不推荐存 state）。">
            <Select
              options={[
                { label: 'AK/SK（Access Key + secret Key，MVP 推荐）', value: 'aksk' },
                { label: 'OIDC（短期 token，Phase 2）', value: 'oidc' },
                { label: '匿名（公开 bucket，不推荐存 state）', value: 'anonymous' },
              ]}
            />
          </Form.Item>
          <Form.Item label="凭据" name="credentialId">
            <Select
              allowClear
              disabled={accessStyle !== 'aksk'}
              placeholder={accessStyle === 'aksk' ? '选择 State 凭据（点击表格"凭据管理"添加）' : '该认证方式不需要凭据'}
              options={creds.map((c) => ({ label: c.name, value: c.id }))}
            />
          </Form.Item>
          <Form.Item label="加密" name="encrypt" valuePropName="checked"
            tooltip="开启后 state 文件在对象存储中加密存储（Server-Side Encryption）。
state 文件含敏感信息（密码/IP/资源拓扑），生产环境必须开启。">
            <Switch />
          </Form.Item>
          <Form.Item label="设为默认" name="isDefault" valuePropName="checked">
            <Switch />
          </Form.Item>
        </Form>
      </Drawer>
      {/* State 凭据管理弹窗 — 从独立 Card 改为 Modal */}
      <Modal
        title="State 凭据管理（AK/SK）"
        open={credModalOpen}
        onCancel={() => setCredModalOpen(false)}
        footer={null}
        width={640}
      >
        <Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 12 }}>
          仅用于 access_style=aksk 的 State 后端（MinIO/OSS/COS/S3）。
        </Paragraph>
        <Space direction="vertical" style={{ width: '100%' }}>
          <Button type="primary" size="small" onClick={() => { credForm.resetFields(); }}>添加凭据</Button>
          <Table<Credential>
            rowKey="id"
            size="small"
            dataSource={creds}
            columns={credColumns}
            pagination={false}
          />
          {/* Inline add form */}
          <Form form={credForm} layout="inline" style={{ marginTop: 8 }}>
            <Form.Item label="名称" name="name" rules={[{ required: true }]}>
              <Input placeholder="MinIO AK/SK" style={{ width: 150 }} />
            </Form.Item>
            <Form.Item label="目标 Host" name="targetHost">
              <Input placeholder="minio:9000" style={{ width: 140 }} />
            </Form.Item>
            <Form.Item label="Access Key" name="username" rules={[{ required: true }]}>
              <Input placeholder="AKIA..." style={{ width: 120 }} />
            </Form.Item>
            <Form.Item label="Secret Key" name="secret" rules={[{ required: true }]}>
              <Input.Password placeholder="****" style={{ width: 120 }} />
            </Form.Item>
            <Form.Item>
              <Button type="primary" onClick={handleAddCred}>添加</Button>
            </Form.Item>
          </Form>
        </Space>
      </Modal>
    </Card>
  )
}

// infra-repo — select from configured Git repos (no duplicate config).
function InfraRepoSection() {
  const [ws, setWs] = useState<Workspace | null>(null)
  const [loading, setLoading] = useState(false)
  const [saving, setSaving] = useState(false)
  const [moduleSources, setModuleSources] = useState<ModuleSource[]>([])
  const [form] = Form.useForm<any>()

  useEffect(() => {
    setLoading(true)
    listModuleSources().then(setModuleSources).catch(() => {})
    getWorkspace()
      .then((saved) => {
        if (saved) {
          setWs(saved)
          form.setFieldsValue({
            name: saved.name,
            selectedSource: saved.remoteUrl,
            defaultBranch: saved.defaultBranch,
          })
        } else {
          form.setFieldsValue({ name: 'infra', defaultBranch: 'main' })
        }
      })
      .catch(() => {})
      .finally(() => setLoading(false))
  }, [form])

  const handleSave = async () => {
    try {
      const v = await form.validateFields()
      setSaving(true)
      // Find the selected Git repo — inherit its credential automatically.
      const selected = moduleSources.find((s) => s.gitUrl === v.selectedSource)
      const saved = await saveWorkspace({
        name: v.name || 'infra',
        remoteUrl: v.selectedSource,
        defaultBranch: v.defaultBranch || selected?.defaultBranch || 'main',
        // Inherit credential from the selected Git repo (no re-entry needed).
        credentialId: selected?.credentialId || '',
      })
      setWs(saved)
      message.success('执行仓库配置已保存（凭证从 Git 仓库继承）')
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    } finally {
      setSaving(false)
    }
  }

  const sourceOptions = moduleSources.map((s) => ({
    label: `${s.name}${s.credentialId ? ' (私有)' : ' (公开)'} — ${s.gitUrl}`,
    value: s.gitUrl,
  }))

  return (
    <Card title="执行仓库（Infra Repo）" size="small" loading={loading}>
      <Paragraph type="secondary" style={{ marginBottom: 12 }}>
        平台把生成的 HCL 推送到这个仓库。直接从已配置的 Git 仓库中选择即可，凭证自动继承，无需重复配置。
      </Paragraph>
      <Form form={form} layout="vertical">
        <Form.Item label="逻辑名称" name="name">
          <Input placeholder="infra" />
        </Form.Item>
        <Form.Item label="选择 Git 仓库" name="selectedSource" rules={[{ required: true, message: '请选择一个 Git 仓库' }]}>
          <Select
            showSearch
            placeholder="选择已配置的 Git 仓库（凭证自动继承）"
            options={sourceOptions}
            filterOption={(input, option) =>
              (option?.label as string)?.toLowerCase().includes(input.toLowerCase())
            }
          />
        </Form.Item>
        <Form.Item label="默认分支" name="defaultBranch">
          <Input placeholder="main" />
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

// State credentials (for aksk state backends) — still explicit because they
// have no parent entity to inline into. Lives here in Backends.
function StateCredentialsSection() {
  const [items, setItems] = useState<Credential[]>([])
  const [loading, setLoading] = useState(false)
  const [modalOpen, setModalOpen] = useState(false)
  const [testing, setTesting] = useState<string | null>(null)
  const [form] = Form.useForm<any>()

  const refresh = () => {
    setLoading(true)
    listCredentials('state')
      .then(setItems)
      .catch((err) => message.error(`加载失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
  }
  useEffect(refresh, [])

  const handleAdd = async () => {
    try {
      const v = await form.validateFields()
      // createCredential is the explicit-API call (kind=state). Kept for the
      // aksk state backend path that has no parent entity.
      const { createCredential } = await import('../api')
      await createCredential({
        kind: 'state',
        name: v.name,
        credentialType: 'aksk',
        targetHost: v.targetHost,
        username: v.username,
        secret: v.secret,
      })
      message.success('State 凭据已保存')
      form.resetFields()
      setModalOpen(false)
      refresh()
    } catch (err: any) {
      if (err?.errorFields) return
      message.error(`保存失败：${err?.message ?? err}`)
    }
  }

  const handleTest = async (id: string) => {
    setTesting(id)
    try {
      const r = await testCredential(id)
      if (r.ok) message.success(`连接成功（${r.latencyMs}ms）`)
      else message.warning(`连接失败：${r.message}`)
    } catch (err: any) {
      message.error(`测试失败：${err?.message ?? err}`)
    } finally {
      setTesting(null)
    }
  }

  const columns: ColumnsType<Credential> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    { title: '目标', dataIndex: 'targetHost', key: 'targetHost' },
    {
      title: '状态',
      key: 'status',
      render: (_, r) => (
        <Space size={4}>
          <Tag color={r.status === 'active' ? 'green' : 'red'}>{r.status}</Tag>
          {r.hasSecret ? <Tag color="blue">已配置</Tag> : <Tag>未配置</Tag>}
        </Space>
      ),
    },
    {
      title: '操作',
      key: 'action',
      width: 160,
      render: (_, r) => (
        <Space size={0}>
          <Button type="link" size="small" loading={testing === r.id} onClick={() => handleTest(r.id)}>
            测试
          </Button>
          <Popconfirm
            title="删除该凭据？"
            onConfirm={() => deleteCredential(r.id).then(refresh)}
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
    <Card
      title="State 凭据（AK/SK）"
      size="small"
      extra={
        <Button type="primary" size="small" onClick={() => setModalOpen(true)}>
          添加
        </Button>
      }
    >
      <Paragraph type="secondary" style={{ marginBottom: 12, fontSize: 12 }}>
        仅用于 access_style=aksk 的 State 后端。OIDC/anonymous 模式无需配。
      </Paragraph>
      <Table<Credential>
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
