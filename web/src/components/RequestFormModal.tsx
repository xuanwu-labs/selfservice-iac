import { useEffect, useMemo, useState } from 'react'
import { Alert, Form, Input, Modal, Select, Spin, Typography, message } from 'antd'
import FormRJSF from '@rjsf/antd'

import { extractUpstreamSelections, filterFormDataBySchema, unsatisfiableDependencies } from '../upstream'
import type { RJSFSchema, RJSFValidationError } from '@rjsf/utils'
import validator from '@rjsf/validator-ajv8'
import {
  createRequest,
  getCatalogItemDetail,
  listCloudAccounts,
  listTeams,
  listUpstreamStacks,
  type CatalogItem,
  type CatalogItemDetail,
  type CloudAccount,
  type Env,
  type Team,
  type UpstreamStackCandidate,
} from '../api'

const { Text } = Typography

interface RequestFormModalProps {
  open: boolean
  catalogItem: CatalogItem | null
  onCancel: () => void
  onSubmit?: (requestId: string) => void
}

interface MetaForm {
  env: Env
  teamId: string
  cloudAccountId: string // W6: UI-only for now (request proto has no field yet)
}

// Default JSON schema used when the backend has not produced a form_schema_json
// for this catalog item. Lets the operator still submit a request (the values
// become free-form text inputs).
const fallbackSchema: RJSFSchema = {
  $schema: 'http://json-schema.org/draft-07/schema#',
  title: '参数',
  type: 'object',
  properties: {
    name: { type: 'string', title: '资源名称', default: '' },
    notes: { type: 'string', title: '备注', default: '' },
  },
  required: ['name'],
}

export default function RequestFormModal({ open, catalogItem, onCancel, onSubmit }: RequestFormModalProps) {
  const [metaForm] = Form.useForm<MetaForm>()
  const [detail, setDetail] = useState<CatalogItemDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  const [rjsfFormData, setRjsfFormData] = useState<Record<string, unknown>>({})
  // W6: teams + cloud accounts come from Admin config for the dropdowns.
  const [teams, setTeams] = useState<Team[]>([])
  const [cloudAccounts, setCloudAccounts] = useState<CloudAccount[]>([])
  const [upstreamDeps, setUpstreamDeps] = useState<UpstreamStackCandidate[]>([])

  // Load teams once.
  useEffect(() => {
    listTeams().then(setTeams).catch(() => {})
  }, [])

  // W14: reset RJSF state when the target item changes — the old item's
  // (or the fallback schema's) keys must not leak into the next submission.
  useEffect(() => {
    setRjsfFormData({})
  }, [catalogItem?.id])

  // W9-5: load cloud accounts FILTERED by the current user's team.
  // When team is selected in the form, re-fetch only the granted accounts.
  const watchTeamId = Form.useWatch('teamId', metaForm)
  useEffect(() => {
    if (watchTeamId) {
      // ListCloudAccounts(team_id) returns only accounts the team is granted.
      listCloudAccounts(watchTeamId).then(setCloudAccounts).catch(() => setCloudAccounts([]))
    } else {
      // No team selected yet — show all (or empty).
      listCloudAccounts().then(setCloudAccounts).catch(() => setCloudAccounts([]))
    }
  }, [watchTeamId])

  // Load the catalog item detail (with form_schema_json) whenever the target
  // changes / the modal opens.
  useEffect(() => {
    if (!open || !catalogItem?.id) {
      setDetail(null)
      setRjsfFormData({})
      return
    }
    setLoading(true)
    getCatalogItemDetail(catalogItem.id)
      .then((d) => {
        setDetail(d)
        setLoading(false)
      })
      .catch((err: any) => {
        message.error(`加载表单 schema 失败：${err?.message ?? err}`)
        setLoading(false)
      })
    // W11: load upstream stack candidates for dependency resolution.
    setUpstreamDeps([])
  }, [open, catalogItem?.id])

  // W11: when env is selected, fetch upstream stack candidates.
  const watchEnv = Form.useWatch('env', metaForm)
  useEffect(() => {
    if (catalogItem?.id && watchEnv) {
      listUpstreamStacks(catalogItem.id, watchEnv)
        .then(setUpstreamDeps)
        .catch(() => setUpstreamDeps([]))
    }
  }, [catalogItem?.id, watchEnv])

  // Parse form_schema_json into a RJSF schema. Falls back when missing/invalid.
  const schema: RJSFSchema = useMemo(() => {
    const raw = detail?.formSchemaJson
    if (!raw) return fallbackSchema
    try {
      const parsed = JSON.parse(raw)
      if (parsed && typeof parsed === 'object') return parsed as RJSFSchema
    } catch {
      // fall through to fallback
    }
    return fallbackSchema
  }, [detail?.formSchemaJson])

  const handleSubmit = async () => {
    if (!catalogItem?.id) return
    let meta: MetaForm
    try {
      meta = await metaForm.validateFields()
    } catch {
      // validation handled by Form
      return
    }
    // W13 F1: a REQUIRED dependency with zero candidates cannot be resolved
    // server-side — block here with guidance instead of letting the request
    // die at generating time.
    const unsatisfied = unsatisfiableDependencies(upstreamDeps)
    if (unsatisfied.length > 0) {
      message.error(
        `无法提交：${unsatisfied
          .map((d) => `必须依赖 ${d.dependsOnLayer}/${d.dependsOnModule}（${d.variableName}）尚未部署，请先申请上游资源`)
          .join('；')}`,
      )
      return
    }

    setSubmitting(true)
    try {
      // W11/W13 F1: upstream selections travel via the proto field
      // selectedUpstreamStacks keyed by BARE variable names — never merged
      // into form_values with the __upstream_ prefix.
      const selectedUpstreamStacks = extractUpstreamSelections(meta as unknown as Record<string, unknown>)
      const result = await createRequest({
        catalogItemId: catalogItem.id,
        envId: meta.env,
        teamId: meta.teamId,
        formData: filterFormDataBySchema(rjsfFormData, schema),
        selectedUpstreamStacks,
      })
      message.success(`已提交 ${catalogItem.name} 申请，工单号 ${result.requestId}`)
      onSubmit?.(result.requestId)
      metaForm.resetFields()
      setRjsfFormData({})
      onCancel()
    } catch (err: any) {
      message.error(`提交失败：${err?.message ?? err}`)
    } finally {
      setSubmitting(false)
    }
  }

  return (
    <Modal
      title={`申请资源 · ${catalogItem?.name ?? ''}`}
      open={open}
      onOk={handleSubmit}
      onCancel={() => {
        metaForm.resetFields()
        setRjsfFormData({})
        onCancel()
      }}
      okText="提交申请"
      cancelText="取消"
      width={720}
      destroyOnClose
      confirmLoading={submitting}
    >
      <Spin spinning={loading}>
        <Form form={metaForm} layout="vertical" initialValues={{ env: undefined, teamId: localStorage.getItem('aether_team_id') || '' }}>
          <Form.Item label="资源" name="resource">
            <Input disabled value={catalogItem?.name} placeholder={catalogItem?.name} />
          </Form.Item>
          <Form.Item label="环境" name="env" rules={[{ required: true, message: '请选择环境' }]}>
            <Select
              placeholder="请选择环境"
              options={[
                { value: 'dev', label: '开发 (dev)' },
                { value: 'staging', label: '预发 (staging)' },
                { value: 'prod', label: '生产 (prod)' },
                { value: 'dr', label: '容灾 (dr)' },
              ]}
            />
          </Form.Item>
          <Form.Item
            label="团队"
            name="teamId"
            rules={[{ required: true, message: '请选择团队' }]}
          >
            <Select
              placeholder="请选择团队"
              options={teams.map((t) => ({ label: `${t.name} (${t.slug})`, value: t.id }))}
              notFoundContent="暂无团队（请先在管理设置创建）"
            />
          </Form.Item>
          <Form.Item
            label="目标云账号"
            name="cloudAccountId"
            tooltip="W6 预留：选目标云账号。当前请求 proto 暂未带此字段，Executor 落地后生效。"
          >
            <Select
              allowClear
              placeholder="选择云账号（可选，Executor 落地后生效）"
              options={cloudAccounts.map((c) => ({
                label: `${c.name} (${c.provider}${c.defaultRegion ? ' / ' + c.defaultRegion : ''})`,
                value: c.id,
              }))}
              notFoundContent="暂无云账号（请先在管理设置 → 云账号 添加）"
            />
          </Form.Item>
          {/* W11: Upstream stack selection for cross-module dependencies */}
          {upstreamDeps.map((dep) => (
            <Form.Item
              key={dep.variableName}
              label={`${dep.dependsOnLayer}/${dep.dependsOnModule} → ${dep.variableName}`}
              name={`__upstream_${dep.variableName}`}
              rules={dep.required && dep.candidates.length > 1 ? [{ required: true, message: `请选择上游 ${dep.dependsOnModule}` }] : []}
              tooltip={`该模块的 ${dep.variableName} 变量依赖 ${dep.dependsOnLayer} 层的 ${dep.dependsOnModule} 模块输出（${dep.outputKey}）`}
            >
              {dep.candidates.length === 0 ? (
                <Alert
                  type={dep.required ? 'error' : 'warning'}
                  showIcon
                  message={`${dep.required ? '必须' : '可选'}依赖 ${dep.dependsOnLayer}/${dep.dependsOnModule} 尚未部署${dep.required ? '，请先申请上游资源' : ''}`}
                  style={{ marginBottom: 0 }}
                />
              ) : dep.candidates.length === 1 ? (
                <Alert
                  type="success"
                  showIcon
                  message={`自动选中：${dep.candidates[0].component}（${dep.candidates[0].env}）`}
                  style={{ marginBottom: 0 }}
                />
              ) : (
                <Select
                  placeholder={`选择 ${dep.dependsOnModule}（共 ${dep.candidates.length} 个可用）`}
                  options={dep.candidates.map((s) => ({
                    label: `${s.component} — ${s.env} (${s.stateKey})`,
                    value: s.id,
                  }))}
                />
              )}
            </Form.Item>
          ))}
        </Form>

        <div style={{ marginTop: 8 }}>
          <Text type="secondary" style={{ display: 'block', marginBottom: 8 }}>
            本表单由模块契约的 <Text code>form_schema_json</Text> 通过 RJSF 动态渲染，平台按 JSON Schema 校验。
          </Text>
          {detail?.formSchemaJson ? null : (
            <Alert
              type="info"
              showIcon
              style={{ marginBottom: 8 }}
              message="该目录项未提供 form_schema_json"
              description="使用通用兜底表单提交。请在管理端为该模块发布时配置表单 schema。"
            />
          )}
          <FormRJSF
            schema={schema}
            validator={validator}
            formData={rjsfFormData}
            onChange={(e) => setRjsfFormData(e.formData as Record<string, unknown>)}
            onError={(errors: RJSFValidationError[]) =>
              message.warning(`表单存在 ${errors.length} 个校验错误`)
            }
            showErrorList={false}
          >
            {/* RJSF renders its own submit button by default; we hide it and
                drive submission through the Modal footer's OK button. */}
            <div style={{ display: 'none' }}>
              <button type="submit" />
            </div>
          </FormRJSF>
        </div>
      </Spin>
    </Modal>
  )
}
