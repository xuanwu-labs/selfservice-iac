import { moduleStatusLabels } from '../enums'
import { useEffect, useMemo, useState } from 'react'
import {
  AutoComplete,
  Button,
  Card,
  Collapse,
  Descriptions,
  Drawer,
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
import { PageContainer } from '@ant-design/pro-components'
import type { ColumnsType } from 'antd/es/table'
import {
  addModuleDependencies,
  fetchModules,
  listGitRefs,
  getModuleDetail,
  listCatalogCategories,
  listModuleSources,
  listTeams,
  publishCatalogItem,
  registerModule,
  type CatalogCategoryDef,
  type ModuleDependency,
  type CatalogLayer,
  type ModuleDetail,
  type Module,
  type ModuleSource,
  type ModuleStatus,
  type Team,
} from '../api'
import { normalizeVersionRef } from '../versionRef'
import { createGitRefsFetcher } from '../gitRefs'

const { Text } = Typography

// W13 F5: keys are the proto enum names from enums.ts — the old lowercase
// keys never matched the numeric values api.ts used to store.
const statusColor: Record<string, string> = {
  VALIDATED: 'green',
  PENDING_VALIDATION: 'blue',
  VALIDATION_FAILED: 'red',
  DEPRECATED: 'default',
  UNKNOWN: 'default',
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
  // W13 F4: cross-module dependency declarations (variable ← upstream output).
  dependencies?: {
    variableName: string
    dependsOnLayer: string
    dependsOnModule: string
    outputKey: string
    required?: boolean
    description?: string
  }[]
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

// Provider options removed — provider is now AUTO-EXTRACTED from the module's
// required_providers at registration time (terraform-config-inspect). The
// frontend no longer asks the user to pick a provider manually.

export default function ModulesPage() {
  const [modules, setModules] = useState<Module[]>([])
  const [loading, setLoading] = useState(false)
  const [activeKey, setActiveKey] = useState<string[]>([])
  const [form] = Form.useForm<RegisterForm>()
  const [publishForm] = Form.useForm<PublishForm>()
  const [publishOpen, setPublishOpen] = useState(false)
  const [publishTarget, setPublishTarget] = useState<Module | null>(null)
  const [publishing, setPublishing] = useState(false)
  const [detailOpen, setDetailOpen] = useState(false)
  const [detailLoading, setDetailLoading] = useState(false)
  const [detail, setDetail] = useState<ModuleDetail | null>(null)
  const [detailContract, setDetailContract] = useState<any>(null)
  // W22: dependency backfill modal (module version target + rows).
  const [addDepsForm] = Form.useForm<{ dependencies: ModuleDependency[] }>()
  const [addDepsOpen, setAddDepsOpen] = useState(false)
  const [addDepsTarget, setAddDepsTarget] = useState<ModuleDetail | null>(null)
  const [addDepsSaving, setAddDepsSaving] = useState(false)
  // W22: registration-time suggestions awaiting operator confirmation.
  const [suggestions, setSuggestions] = useState<ModuleDependency[] | null>(null)
  const [suggestTarget, setSuggestTarget] = useState<{ moduleVersionId: string; name: string } | null>(null)
  const [suggestSaving, setSuggestSaving] = useState(false)
  // W6: teams / module sources come from the Admin config. The credential is
  // implicit: picking a preset source = using that source's attached
  // credential (the credentialId is read from the source row, NOT a form
  // field). For a manually-typed URL, inline token fields appear.
  const [teams, setTeams] = useState<Team[]>([])
  const [moduleSources, setModuleSources] = useState<ModuleSource[]>([])
  // selectedSource tracks which preset was chosen (for credential lookup).
  // Null = manual URL entry.
  const [selectedSource, setSelectedSource] = useState<ModuleSource | null>(null)
  // W23: remote refs auto-fetched for the version picker (ls-remote via
  // backend ListGitRefs — the operator picks what the remote actually has).
  // The fetch is debounced (300ms) and stale responses are discarded: the
  // git source input used to fire one backend ls-remote per keystroke.
  const [gitRefs, setGitRefs] = useState<{ branches: string[]; tags: string[] } | null>(null)
  const [refsLoading, setRefsLoading] = useState(false)
  const gitRefsFetcher = useMemo(
    () => createGitRefsFetcher(listGitRefs, setGitRefs, setRefsLoading),
    [],
  )
  useEffect(() => () => gitRefsFetcher.cancel(), [gitRefsFetcher])
  const fetchGitRefs = (gitUrl: string, credId?: string) => {
    gitRefsFetcher.schedule(gitUrl, credId)
  }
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

  const openDetail = async (mod: Module) => {
    setDetailOpen(true)
    setDetailLoading(true)
    setDetail(null)
    setDetailContract(null)
    try {
      const d = await getModuleDetail(mod.id)
      setDetail(d)
      // Also fetch the contract JSON for the variables/outputs tables.
      // The ListModules response may have it in contractJson; otherwise fetch via getModule.
      if (mod.contractJson) {
        setDetailContract(JSON.parse(mod.contractJson))
      }
    } catch {
      // If getModuleDetail fails, still show basic info from the list row.
      setDetail({
        id: mod.id, name: mod.name, gitSource: mod.gitSource, modulePath: mod.modulePath,
        provider: mod.provider, description: '', status: mod.status,
        ownerTeamId: '', versions: [],
      })
    } finally {
      setDetailLoading(false)
    }
  }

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
      fetchGitRefs(src.gitUrl, src.credentialId || undefined)
    }
  }

  // onGitSourceChange: if the user typed a custom URL (not from the dropdown),
  // selectedSource goes null → inline token fields appear.
  const onGitSourceChange = (value: string) => {
    const matched = moduleSources.find((s) => s.gitUrl === value)
    setSelectedSource(matched || null)
    fetchGitRefs(value, matched?.credentialId || undefined)
  }

  const handleRegister = async () => {
    try {
      const values = await form.validateFields()
      // Strip dropdown decoration prefixes / whitespace from the version
      // field; '' (= default branch) falls back to 'main' like before.
      const version = normalizeVersionRef(values.version ?? '')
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
        version: version || 'main', // '' (empty) = default branch, backend default is main
        provider: '', // AUTO-EXTRACTED from required_providers — no longer user-chosen
        name: values.displayName,
        ownerTeamId: values.team,
        gitCredentialId: credId,
        // W13 F4: dependency declarations drive downstream injection + the
        // request-form hide-set (backend R1) — no UI meant module_dependencies
        // stayed empty and ListUpstreamStacks returned nothing.
        dependencies: (values.dependencies ?? []).filter(
          (d: any) => d?.variableName && d?.dependsOnModule && d?.outputKey,
        ),
      })
      message.success(`已注册模块 ${values.displayName}@${version || 'main'}`)
      form.resetFields()
      load()

      // W22: surface backend dependency suggestions for operator confirmation
      // (variable ↔ upstream output name-match computed server-side).
      if ((result.suggestedDependencies?.length ?? 0) > 0) {
        setSuggestions(result.suggestedDependencies ?? null)
        setSuggestTarget({ moduleVersionId: result.moduleVersionId, name: values.displayName })
      }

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
            version: version || 'main',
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

  // W22: open the backfill modal for a module version (empty rows to start).
  const openAddDeps = (d: ModuleDetail | null) => {
    if (!d?.moduleVersionId) return
    setAddDepsTarget(d)
    addDepsForm.resetFields()
    setAddDepsOpen(true)
  }

  const handleAddDeps = async () => {
    if (!addDepsTarget?.moduleVersionId) return
    const values = await addDepsForm.validateFields()
    const deps = (values.dependencies ?? []).filter(
      (d: any) => d?.variableName && d?.dependsOnModule && d?.outputKey,
    )
    if (deps.length === 0) {
      message.warning('请至少填写一条完整的依赖声明（变量名 / 上游模块 / 上游输出）')
      return
    }
    setAddDepsSaving(true)
    try {
      const { added } = await addModuleDependencies(addDepsTarget.moduleVersionId, deps)
      message.success(`已追加 ${added} 条依赖声明`)
      setAddDepsOpen(false)
      load()
      // Refresh the open drawer if it shows the same module.
      if (detail?.id === addDepsTarget.id) {
        getModuleDetail(addDepsTarget.id).then(setDetail).catch(() => {})
      }
    } catch (err: any) {
      message.error(`追加依赖失败：${err?.message ?? err}`)
    } finally {
      setAddDepsSaving(false)
    }
  }

  // W22: confirm backend-suggested dependencies right after registration.
  const handleConfirmSuggestions = async () => {
    if (!suggestTarget?.moduleVersionId || !suggestions?.length) return
    setSuggestSaving(true)
    try {
      const { added } = await addModuleDependencies(suggestTarget.moduleVersionId, suggestions)
      message.success(`已按建议追加 ${added} 条依赖声明`)
      setSuggestions(null)
      setSuggestTarget(null)
      load()
    } catch (err: any) {
      message.error(`保存建议依赖失败：${err?.message ?? err}`)
    } finally {
      setSuggestSaving(false)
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
    { title: 'Provider', dataIndex: 'provider', key: 'provider', render: (p) => p ? <Tag color="blue">{p}</Tag> : <Tag>自动提取</Tag> },
    { title: '变量数', dataIndex: 'varCount', key: 'varCount' },
    { title: '输出数', dataIndex: 'outputCount', key: 'outputCount' },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s: string) => <Tag color={statusColor[s] ?? 'default'}>{moduleStatusLabels[s] ?? s}</Tag>,
    },
    {
      title: '操作',
      key: 'action',
      render: (_, record) => (
        <Space>
          <Button type="link" size="small" onClick={() => openDetail(record)}>
            详情
          </Button>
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
            disabled={record.status === 'DEPRECATED' || record.status === 'VALIDATION_FAILED'}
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
    <PageContainer subTitle="注册 Git 模块并发布到服务目录">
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
            <Input placeholder="atomic/ecs" style={{ width: 200 }} />
          </Form.Item>
          <Form.Item
            label="版本/分支"
            name="version"
            tooltip="Git ref（tag/branch/commit）。选择 Git 源后自动拉取远端分支与标签，也可直接输入任意 ref（commit SHA 等）；留空则用默认分支"
          >
            {/* AutoComplete (not Select): the field must accept free-typed
                refs too — ListGitRefs fails for private repos / git@ URLs,
                and commit SHAs are never listed. Display labels carry a
                decoration prefix; normalizeVersionRef strips it at submit. */}
            <AutoComplete
              style={{ width: 180 }}
              allowClear
              placeholder={refsLoading ? '拉取远端…' : '留空=默认分支'}
              notFoundContent={refsLoading ? '拉取远端…' : '可手动输入分支/标签'}
              options={[
                ...(gitRefs?.branches ?? []).map((b) => ({ value: b, label: `⑂ ${b}` })),
                ...(gitRefs?.tags ?? []).map((t) => ({ value: t, label: `🏷 ${t}` })),
              ]}
              filterOption={(input, option) =>
                (option?.value as string)?.toLowerCase().includes(input.toLowerCase())
              }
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

          {/* W13 F4: dependency declarations at registration time (Spacelift-
              style explicit deps). These rows drive the platform's injection
              (terraform_remote_state) AND the request-form hide-set. */}
          <Form.Item label="依赖声明" style={{ marginBottom: 0 }}>
            <Form.List name="dependencies">
              {(fields, { add, remove }) => (
                <>
                  {fields.map(({ key, name, ...restField }) => (
                    <Space key={key} style={{ display: 'flex', marginBottom: 4 }} align="baseline">
                      <Form.Item {...restField} name={[name, 'variableName']} noStyle
                        rules={[{ required: true, message: '变量名必填' }]}>
                        <Input placeholder="变量名 (vpc_id)" style={{ width: 130 }} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'dependsOnLayer']} noStyle initialValue="global">
                        <Select style={{ width: 110 }} options={[
                          { value: 'global', label: 'global 层' },
                          { value: 'middleware', label: 'middleware 层' },
                          { value: 'application', label: 'application 层' },
                        ]} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'dependsOnModule']} noStyle
                        rules={[{ required: true, message: '上游模块必填' }]}>
                        <Input placeholder="上游模块 (vpc)" style={{ width: 120 }} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'outputKey']} noStyle
                        rules={[{ required: true, message: '输出键必填' }]}>
                        <Input placeholder="输出键 (vpc_id)" style={{ width: 130 }} />
                      </Form.Item>
                      <Form.Item {...restField} name={[name, 'required']} noStyle valuePropName="checked" initialValue={true}>
                        <Select style={{ width: 90 }} options={[
                          { value: true, label: '必须' },
                          { value: false, label: '可选' },
                        ]} />
                      </Form.Item>
                      <Button type="link" danger onClick={() => remove(name)}>删除</Button>
                    </Space>
                  ))}
                  <Button type="dashed" onClick={() => add({ dependsOnLayer: 'global', required: true })} style={{ width: '100%' }}>
                    + 添加依赖（本模块变量 ← 上游模块输出）
                  </Button>
                </>
              )}
            </Form.List>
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

      {/* 模块详情 Drawer — 变量表 / 输出表 / Provider / 版本 / 依赖 */}
      <Drawer
        title={detail ? `模块详情 · ${detail.name}` : '模块详情'}
        open={detailOpen}
        onClose={() => setDetailOpen(false)}
        width={720}
      >
        {detailLoading ? (
          <p>加载中...</p>
        ) : detail ? (
          <Space direction="vertical" size="large" style={{ width: '100%' }}>
            <Descriptions title="基本信息" column={2} size="small" bordered>
              <Descriptions.Item label="名称">{detail.name}</Descriptions.Item>
              <Descriptions.Item label="Provider">{detail.provider || '自动提取'}</Descriptions.Item>
              <Descriptions.Item label="Git 源" span={2}>
                <Typography.Text copyable code>{detail.gitSource}</Typography.Text>
              </Descriptions.Item>
              <Descriptions.Item label="模块路径">{detail.modulePath || '根目录'}</Descriptions.Item>
              <Descriptions.Item label="状态">
                <Tag color={detail.status === 'VALIDATED' || detail.status === 'MODULE_STATUS_VALIDATED' ? 'green' : 'orange'}>
                  {detail.status}
                </Tag>
              </Descriptions.Item>
              <Descriptions.Item label="描述" span={2}>{detail.description || '—'}</Descriptions.Item>
            </Descriptions>

            {/* 版本历史 */}
            {detail.versions.length > 0 && (
              <Card title="版本历史" size="small">
                <Table
                  rowKey="version"
                  size="small"
                  pagination={false}
                  dataSource={detail.versions}
                  columns={[
                    { title: '版本', dataIndex: 'version', key: 'version' },
                    { title: 'Commit', dataIndex: 'commitSha', key: 'commitSha', render: (v) => v ? <Typography.Text code>{v.substring(0, 8)}</Typography.Text> : '—' },
                    { title: '注册时间', dataIndex: 'registeredAt', key: 'registeredAt', render: (v) => v ? new Date(v).toLocaleString() : '—' },
                  ]}
                />
              </Card>
            )}

            {/* 变量表 */}
            {detailContract?.variables?.length > 0 && (
              <Card title={`变量 (${detailContract.variables.length})`} size="small">
                <Table
                  rowKey="name"
                  size="small"
                  pagination={{ pageSize: 10 }}
                  dataSource={detailContract.variables}
                  columns={[
                    { title: '名称', dataIndex: 'name', key: 'name', width: 180, ellipsis: true },
                    { title: '类型', dataIndex: 'type', key: 'type', width: 150, ellipsis: true,
                      render: (t) => <Typography.Text code style={{ fontSize: 12 }}>{t}</Typography.Text> },
                    { title: '必填', dataIndex: 'required', key: 'required', width: 60,
                      render: (r) => r ? <Tag color="red">必填</Tag> : <Tag>可选</Tag> },
                    { title: '敏感', dataIndex: 'sensitive', key: 'sensitive', width: 60,
                      render: (s) => s ? <Tag color="orange">敏感</Tag> : null },
                    { title: '默认值', dataIndex: 'default', key: 'default', ellipsis: true,
                      render: (d) => d !== null && d !== undefined ? <Typography.Text code>{JSON.stringify(d)}</Typography.Text> : <Typography.Text type="secondary">无</Typography.Text> },
                    { title: '描述', dataIndex: 'description', key: 'description', ellipsis: true,
                      render: (d) => d || '—' },
                  ]}
                />
              </Card>
            )}

            {/* 输出表 */}
            {detailContract?.outputs?.length > 0 && (
              <Card title={`输出 (${detailContract.outputs.length})`} size="small">
                <Table
                  rowKey="name"
                  size="small"
                  pagination={false}
                  dataSource={detailContract.outputs}
                  columns={[
                    { title: '名称', dataIndex: 'name', key: 'name', width: 180 },
                    { title: '敏感', dataIndex: 'sensitive', key: 'sensitive', width: 60,
                      render: (s) => s ? <Tag color="orange">敏感</Tag> : null },
                    { title: '描述', dataIndex: 'description', key: 'description', ellipsis: true },
                  ]}
                />
              </Card>
            )}

            {/* Provider 要求 */}
            {detailContract?.providers?.length > 0 && (
              <Card title="Provider 要求" size="small">
                <Space wrap>
                  {detailContract.providers.map((p: any) => (
                    <Tag key={p.local_name} color="blue">
                      {p.local_name} = {p.source} {p.constraints?.join(', ')}
                    </Tag>
                  ))}
                </Space>
              </Card>
            )}

            {/* 依赖声明（W22：数据来自后端 module_dependencies，随
                ListModules/GetModule 返回；前端只渲染） */}
            {(detail?.dependencies?.length ?? 0) > 0 ? (
              <Card title={`模块依赖 (${detail!.dependencies!.length})`} size="small">
                <Typography.Paragraph type="secondary" style={{ fontSize: 12, marginBottom: 8 }}>
                  声明"本模块变量 ← 上游模块输出"，存于后端 module_dependencies 表：
                  驱动申请表单隐藏注入变量、上游 Stack 选择、codegen 跨层 remote_state
                  注入与销毁依赖闸门。
                </Typography.Paragraph>
                <Table
                  rowKey="variableName"
                  size="small"
                  pagination={false}
                  dataSource={detail!.dependencies}
                  columns={[
                    { title: '本模块变量', dataIndex: 'variableName', key: 'variableName', width: 140 },
                    { title: '依赖层', dataIndex: 'dependsOnLayer', key: 'dependsOnLayer', width: 100 },
                    { title: '依赖模块', dataIndex: 'dependsOnModule', key: 'dependsOnModule', width: 120 },
                    { title: '上游输出', dataIndex: 'outputKey', key: 'outputKey', width: 120 },
                    { title: '必需', dataIndex: 'required', key: 'required', width: 60,
                      render: (r) => r ? <Tag color="red">必需</Tag> : <Tag>可选</Tag> },
                    { title: '说明', dataIndex: 'description', key: 'description', ellipsis: true },
                  ]}
                />
              </Card>
            ) : (
              <Card title="模块依赖" size="small">
                <Typography.Paragraph type="secondary" style={{ fontSize: 12 }}>
                  该版本未声明跨模块依赖。声明后平台才会注入上游输出并在申请时提供上游
                  Stack 选择。
                </Typography.Paragraph>
                <Button size="small" onClick={() => openAddDeps(detail)} disabled={!detail?.moduleVersionId}>
                  补充依赖声明
                </Button>
              </Card>
            )}
          </Space>
        ) : (
          <Empty description="无法加载模块详情" />
        )}
      </Drawer>

      {/* W22: 注册后建议确认 —— 后端同名匹配出的依赖提案，操作者确认入库 */}
      <Modal
        title="检测到可能的跨模块依赖"
        open={!!suggestions}
        onCancel={() => { setSuggestions(null); setSuggestTarget(null) }}
        confirmLoading={suggestSaving}
        okText={`采纳 ${suggestions?.length ?? 0} 条建议`}
        cancelText="暂不"
        onOk={handleConfirmSuggestions}
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 13 }}>
          平台将 <Text code>{suggestTarget?.name}</Text> 的变量与已注册模块的输出做了同名匹配，
          以下依赖建议由后端计算。采纳后写入 module_dependencies：申请表单将隐藏这些变量并
          改为上游 Stack 选择，codegen 注入 terraform_remote_state。请确认无误。
        </Typography.Paragraph>
        <Table
          rowKey="variableName"
          size="small"
          pagination={false}
          dataSource={suggestions ?? []}
          columns={[
            { title: '本模块变量', dataIndex: 'variableName', key: 'variableName' },
            { title: '依赖层', dataIndex: 'dependsOnLayer', key: 'dependsOnLayer', width: 100 },
            { title: '依赖模块', dataIndex: 'dependsOnModule', key: 'dependsOnModule', width: 120 },
            { title: '上游输出', dataIndex: 'outputKey', key: 'outputKey', width: 120 },
            { title: '必需', dataIndex: 'required', key: 'required', width: 70,
              render: (r) => (r ? <Tag color="red">必需</Tag> : <Tag>可选</Tag>) },
          ]}
        />
      </Modal>

      {/* W22: 依赖补声明 —— 为已注册版本追加 module_dependencies */}
      <Modal
        title={`补充依赖声明${addDepsTarget ? ` · ${addDepsTarget.name}` : ''}`}
        open={addDepsOpen}
        onCancel={() => setAddDepsOpen(false)}
        confirmLoading={addDepsSaving}
        okText="保存声明"
        cancelText="取消"
        onOk={handleAddDeps}
      >
        <Typography.Paragraph type="secondary" style={{ fontSize: 13 }}>
          声明"本模块变量 ← 上游模块输出"。同名变量已有声明时后端会自动跳过（幂等）。
        </Typography.Paragraph>
        <Form form={addDepsForm} layout="vertical">
          <Form.List name="dependencies" initialValue={[{ dependsOnLayer: 'global' }]}>
            {(fields, { add, remove }) => (
              <>
                {fields.map(({ key, name, ...restField }) => (
                  <Space key={key} style={{ display: 'flex', marginBottom: 4 }} align="baseline">
                    <Form.Item {...restField} name={[name, 'variableName']} noStyle
                      rules={[{ required: true, message: '变量名必填' }]}>
                      <Input placeholder="变量名 (vpc_id)" style={{ width: 130 }} />
                    </Form.Item>
                    <Form.Item {...restField} name={[name, 'dependsOnLayer']} noStyle initialValue="global">
                      <Select style={{ width: 110 }} options={[
                        { value: 'global', label: 'global 层' },
                        { value: 'middleware', label: 'middleware 层' },
                        { value: 'application', label: 'application 层' },
                      ]} />
                    </Form.Item>
                    <Form.Item {...restField} name={[name, 'dependsOnModule']} noStyle
                      rules={[{ required: true, message: '上游模块必填' }]}>
                      <Input placeholder="上游模块 (vpc)" style={{ width: 120 }} />
                    </Form.Item>
                    <Form.Item {...restField} name={[name, 'outputKey']} noStyle
                      rules={[{ required: true, message: '上游输出必填' }]}>
                      <Input placeholder="上游输出 (vpc_id)" style={{ width: 130 }} />
                    </Form.Item>
                    <Button type="text" danger onClick={() => remove(name)}>删除</Button>
                  </Space>
                ))}
                <Button type="dashed" block onClick={() => add({ dependsOnLayer: 'global' })}>
                  + 添加依赖
                </Button>
              </>
            )}
          </Form.List>
        </Form>
      </Modal>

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
    </PageContainer>
  )
}
