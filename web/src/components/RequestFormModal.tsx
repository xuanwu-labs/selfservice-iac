// RequestFormModal: golden-path request form (W15).
//
// Design contract (product decision 2026-08-30):
//   - The frontend stores ZERO business data. Every field, every default and
//     every required flag comes from the backend's form_schema_json — which
//     itself was extracted from the atomic module's variables.tf at
//     registration. No fallback schema is fabricated client-side (the old
//     fallback caused the W14 stale-key leak).
//   - Golden path: the user fills ONLY "required without default" fields
//     (primary section). Everything else renders pre-filled with the
//     module's own defaults, collapsed under "advanced" — editable, but out
//     of the critical path.
//   - Empty-string values are dropped at submit so module defaults apply
//     verbatim (normalizeFormSubmit).
import { useEffect, useMemo, useState } from 'react'
import { Alert, Button, Collapse, Form, Input, Modal, Select, Spin, Typography, message } from 'antd'
import FormRJSF from '@rjsf/antd'

import { extractUpstreamSelections, unsatisfiableDependencies } from '../upstream'
import { buildDefaultFormData, missingPrimaryFields, normalizeFormSubmit, splitGoldenSchema } from '../goldenForm'
import { sensitiveUiSchema } from '../sensitiveFields'
import type { RJSFSchema } from '@rjsf/utils'
import validator from '@rjsf/validator-ajv8'
import {
  createRequest,
  getCatalogItemDetail,
  listRequestableCloudAccounts,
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
  cloudAccountId: string // UI-only for now (request proto has no field yet)
}

export default function RequestFormModal({ open, catalogItem, onCancel, onSubmit }: RequestFormModalProps) {
  const [metaForm] = Form.useForm<MetaForm>()
  const [detail, setDetail] = useState<CatalogItemDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [submitting, setSubmitting] = useState(false)
  // Golden-path split state: primary (must fill) vs advanced (module defaults).
  const [primaryData, setPrimaryData] = useState<Record<string, unknown>>({})
  const [advancedData, setAdvancedData] = useState<Record<string, unknown>>({})
  const [teams, setTeams] = useState<Team[]>([])
  const [cloudAccounts, setCloudAccounts] = useState<CloudAccount[]>([])
  const [upstreamDeps, setUpstreamDeps] = useState<UpstreamStackCandidate[]>([])

  useEffect(() => {
    listTeams().then(setTeams).catch(() => {})
  }, [])

  // W26: the account dropdown is team-governed (D23) — refetch whenever the
  // operator switches teams; empty list means "this team has no grants".
  const watchedTeamId = Form.useWatch('teamId', metaForm)
  useEffect(() => {
    if (!open || !watchedTeamId) {
      setCloudAccounts([])
      return
    }
    listRequestableCloudAccounts(watchedTeamId).then(setCloudAccounts).catch(() => setCloudAccounts([]))
  }, [open, watchedTeamId])

  useEffect(() => {
    if (!open || !catalogItem?.id) return
    setLoading(true)
    getCatalogItemDetail(catalogItem.id)
      .then(setDetail)
      .catch(() => setDetail(null))
      .finally(() => setLoading(false))
  }, [open, catalogItem?.id])

  const watchEnv = Form.useWatch('env', metaForm)
  useEffect(() => {
    if (catalogItem?.id && watchEnv) {
      listUpstreamStacks(catalogItem.id, watchEnv)
        .then(setUpstreamDeps)
        .catch(() => setUpstreamDeps([]))
    }
  }, [catalogItem?.id, watchEnv])

  // The form schema comes from the backend ONLY (extracted from the module's
  // variables.tf at registration). No client-side fallback: without a schema
  // we tell the user instead of inventing fields.
  const schema: RJSFSchema | null = useMemo(() => {
    const raw = detail?.formSchemaJson
    if (!raw) return null
    try {
      const parsed = JSON.parse(raw)
      if (parsed && typeof parsed === 'object' && Object.keys(parsed.properties ?? {}).length > 0) {
        return parsed as RJSFSchema
      }
    } catch {
      // fall through to null
    }
    return null
  }, [detail?.formSchemaJson])

  // Golden split is recomputed from the backend schema — never stored.
  const golden = useMemo(() => splitGoldenSchema(schema), [schema])

  // Sensitive fields (D51): schema properties declaring "ui:widget": "password"
  // render as masked inputs. @rjsf/antd already registers PasswordWidget; the
  // hint only needs to reach RJSF as uiSchema (it does not read ui hints from
  // the schema body).
  const uiSchema = useMemo(() => sensitiveUiSchema(schema), [schema])

  // Reset form state when the target item changes.
  useEffect(() => {
    setPrimaryData({})
    setAdvancedData({})
  }, [catalogItem?.id])

  // Pre-fill advanced state from the backend defaults so the user sees (and
  // can edit) exactly what variables.tf declared.
  // W16 backfill: the form opens PRE-FILLED with the effective baseline —
  // backend defaults (S1 module default merged with S2 catalog defaults
  // server-side at GetCatalogItem). Each section backfills from its own
  // sub-schema so the values always come from the backend, never the client.
  useEffect(() => {
    if (!schema) return
    const g = splitGoldenSchema(schema)
    setAdvancedData(buildDefaultFormData(g.advanced))
    setPrimaryData(buildDefaultFormData(g.primary))
  }, [schema])

  const handleSubmit = async () => {
    if (!catalogItem?.id) return
    let meta: MetaForm
    try {
      meta = await metaForm.validateFields()
    } catch {
      return
    }

    // Golden-path guard: every required-without-default field must be filled.
    // (The old flow bypassed RJSF validation entirely — empty required values
    // reached terraform and failed the plan.)
    const missing = missingPrimaryFields(primaryData, golden.primary)
    if (missing.length > 0) {
      message.error(`请填写必填参数：${missing.join('、')}`)
      return
    }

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
      const selectedUpstreamStacks = extractUpstreamSelections(meta as unknown as Record<string, unknown>)
      const merged = { ...advancedData, ...primaryData }
      const result = await createRequest({
        catalogItemId: catalogItem.id,
        envId: meta.env,
        teamId: meta.teamId,
        // Drop empty strings (module defaults apply) and keys outside the schema.
        formData: normalizeFormSubmit(merged, schema),
        selectedUpstreamStacks,
      })
      message.success(`已提交 ${catalogItem.name} 申请，工单号 ${result.requestId}`)
      onSubmit?.(result.requestId)
      metaForm.resetFields()
      setPrimaryData({})
      setAdvancedData({})
      onCancel()
    } catch (err: any) {
      message.error(`提交失败：${err?.message ?? err}`)
    } finally {
      setSubmitting(false)
    }
  }

  const resetAndCancel = () => {
    metaForm.resetFields()
    setPrimaryData({})
    setAdvancedData({})
    onCancel()
  }

  return (
    <Modal
      title={`申请资源 · ${catalogItem?.name ?? ''}`}
      open={open}
      onOk={handleSubmit}
      onCancel={resetAndCancel}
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
          <Form.Item label="团队" name="teamId" rules={[{ required: true, message: '请选择团队' }]}>
            <Select
              placeholder="请选择团队"
              options={teams.map((t) => ({ label: t.name, value: t.id }))}
              onChange={(v) => localStorage.setItem('aether_team_id', String(v))}
            />
          </Form.Item>
          <Form.Item
            label="目标云账号"
            name="cloudAccountId"
            tooltip="云账号在管理设置 → 云账号 中配置；平台按团队授权自动注入凭据"
          >
            <Select
              allowClear
              placeholder="选择云账号（可选，Executor 落地后生效）"
              options={cloudAccounts.map((c) => ({
                label: `${c.name}${c.accountId ? ' · ' + c.accountId : ''} (${c.provider}${c.defaultRegion ? ' / ' + c.defaultRegion : ''})`,
                value: c.id,
              }))}
              notFoundContent={watchedTeamId ? "当前团队无可用云账号（需管理员在管理设置授权）" : "请先选择团队"}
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
                    label: `${s.component} — ${s.env}`,
                    value: s.id,
                  }))}
                />
              )}
            </Form.Item>
          ))}
        </Form>

        <div style={{ marginTop: 8 }}>
          {schema ? null : (
            <Alert
              type="warning"
              showIcon
              style={{ marginBottom: 8 }}
              message="该目录项暂无表单契约"
              description="模块注册时未能从 variables.tf 提取表单 schema，无法提交申请。请重新注册模块。"
            />
          )}

          {schema && Object.keys(golden.primary.properties).length > 0 && (
            <>
              <Text strong style={{ display: 'block', marginBottom: 8 }}>
                参数填写（带 * 为必填）
              </Text>
              <FormRJSF
                schema={golden.primary as RJSFSchema}
                uiSchema={uiSchema}
                validator={validator}
                formData={primaryData}
                onChange={(e) => setPrimaryData(e.formData as Record<string, unknown>)}
                showErrorList={false}
                liveValidate
              >
                <div style={{ display: 'none' }}>
                  <button type="submit" />
                </div>
              </FormRJSF>
            </>
          )}

          {schema && golden.advancedKeys.length > 0 && (
            <div style={{ marginTop: 8 }}>
              <div style={{ display: 'flex', alignItems: 'center', gap: 8, marginBottom: 4 }}>
                <Text strong>参数（已回填默认值，可直接修改）</Text>
                <Button
                  size="small"
                  onClick={() => {
                    setAdvancedData(buildDefaultFormData(golden.advanced))
                    setPrimaryData(buildDefaultFormData(golden.primary))
                  }}
                >
                  恢复默认值
                </Button>
              </div>
              <Collapse
                // W25 golden-path fix: collapsed by default — the primary
                // section stays minimal; defaults are still backfilled and
                // editable by expanding this panel.
                items={[
                {
                  key: 'adv',
                  label: `模块默认参数（${golden.advancedKeys.length} 项，来自 variables.tf / 目录默认）`,
                  children: (
                    <>
                      <Text type="secondary" style={{ display: 'block', marginBottom: 8 }}>
                        默认值提取自模块 variables.tf，留空即沿用模块默认。
                      </Text>
                      <FormRJSF
                        schema={golden.advanced as RJSFSchema}
                        uiSchema={uiSchema}
                        validator={validator}
                        formData={advancedData}
                        onChange={(e) => setAdvancedData(e.formData as Record<string, unknown>)}
                        showErrorList={false}
                      >
                        <div style={{ display: 'none' }}>
                          <button type="submit" />
                        </div>
                      </FormRJSF>
                    </>
                  ),
                },
                ]}
              />
            </div>
          )}
        </div>
      </Spin>
    </Modal>
  )
}
