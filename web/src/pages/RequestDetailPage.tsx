import { useCallback, useEffect, useState } from 'react'
import { Alert, Button, Card, Col, Descriptions, Empty, Popconfirm, Row, Space, Spin, Steps, Tag, Timeline, Typography, message } from 'antd'
import { PageContainer } from '@ant-design/pro-components'
import { useNavigate, useParams } from 'react-router-dom'
import {
  decideApproval,
  fetchPendingApprovals,
  fetchRequestDetail,
  getCatalogItemDetail,
  startApply,
  startPlan,
  type Env,
  type RequestDetail,
  type RequestStatus,
} from '../api'
import { displayFormValues, formFieldLabel } from '../sensitiveFields'

const { Title, Text } = Typography

const statusColor: Partial<Record<RequestStatus, string>> = {
  draft: 'default',
  submitted: 'default',
  generating: 'cyan',
  code_generated: 'cyan',
  planning: 'blue',
  plan_ready: 'blue',
  pending_approval: 'orange',
  applying: 'processing',
  reconciling: 'cyan',
  completed: 'green',
  succeeded: 'green',
  failed: 'red',
  failed_retryable: 'volcano',
  failed_terminal: 'red',
  rejected: 'red',
  cancelled: 'default',
  waiting_manual: 'warning',
}
const statusLabel: Partial<Record<RequestStatus, string>> = {
  draft: '草稿',
  submitted: '已提交',
  generating: '生成代码中',
  code_generated: '已生成代码',
  planning: 'Plan 执行中',
  plan_ready: 'Plan 就绪',
  pending_approval: '待审批',
  applying: 'Apply 中',
  reconciling: '同步中',
  completed: '已完成',
  succeeded: '已完成',
  failed: '失败',
  failed_retryable: '失败(可重试)',
  failed_terminal: '失败(终态)',
  rejected: '已拒绝',
  cancelled: '已取消',
  waiting_manual: '等待人工',
}
const envColor: Partial<Record<Env, string>> = { dev: 'green', staging: 'orange', prod: 'red' }

export default function RequestDetailPage() {
  const { id } = useParams<{ id: string }>()
  const navigate = useNavigate()
  const [detail, setDetail] = useState<RequestDetail | null>(null)
  const [loading, setLoading] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const [advancing, setAdvancing] = useState(false)
  // Form schema of the request's catalog item — drives the password-field
  // masking in the 表单参数 card (null when the fetch/parse fails: the display
  // logic then still masks sealed/scrubbed marker values).
  const [formSchema, setFormSchema] = useState<Record<string, any> | null>(null)

  // load: refetch the detail (real getRequest + listRequestEvents + getArtifact
  // in api.ts). Swallows errors into a banner so the 5s polling interval can
  // keep retrying on transient failures without unmounting the page.
  const load = useCallback(async () => {
    if (!id) return
    setLoading(true)
    try {
      const data = await fetchRequestDetail(id)
      setDetail(data)
      setError(null)
    } catch (err: any) {
      setError(err?.message ?? String(err))
    } finally {
      setLoading(false)
    }
  }, [id])

  useEffect(() => {
    load()
    // Poll every 5s so the steps / timeline advance as the backend transitions
    // status (mirrors the list page). Detail is a long-lived view while waiting
    // on plan/approval, so auto-refresh is the expected UX.
    const timer = setInterval(load, 5000)
    return () => clearInterval(timer)
  }, [load])

  // Fetch the catalog item's form schema once the request is known; it names
  // which fields are password-declared (sensitive display rule, D51).
  useEffect(() => {
    if (!detail?.catalogItemId) return
    let alive = true
    getCatalogItemDetail(detail.catalogItemId)
      .then((d) => {
        if (!alive) return
        try {
          const parsed = d.formSchemaJson ? JSON.parse(d.formSchemaJson) : null
          setFormSchema(parsed && typeof parsed === 'object' ? parsed : null)
        } catch {
          setFormSchema(null)
        }
      })
      .catch(() => {
        if (alive) setFormSchema(null)
      })
    return () => {
      alive = false
    }
  }, [detail?.catalogItemId])

  // Fix 5: advance the request. plan_ready → StartPlan (Pipeline runs the
  // plan → pending_approval); applying → StartApply (Pipeline runs the
  // apply → completed). The button only renders for actionable statuses.
  const handleAdvance = async () => {
    if (!id || !detail) return
    setAdvancing(true)
    try {
      if (detail.statusKey === 'plan_ready') {
        await startPlan(id)
        message.success('已启动 Plan')
      } else if (detail.statusKey === 'applying') {
        await startApply(id)
        message.success('已启动 Apply')
      } else if (detail.statusKey === 'failed_retryable') {
        // W13 F7: the 重试 button previously did nothing for failed_retryable
        // (no branch matched). Re-drive the pipeline from the plan stage —
        // idempotency no longer dedups failed requests (backend W13 B5).
        await startPlan(id)
        message.success('已重新发起（从 Plan 阶段恢复）')
      }
      load()
    } catch (err: any) {
      message.error(`推进失败：${err?.message ?? err}`)
    } finally {
      setAdvancing(false)
    }
  }

  // W8-A: approve/reject from the detail page (was only on ApprovalPage).
  const handleApprove = async (decision: 'approved' | 'rejected') => {
    if (!id) return
    setAdvancing(true)
    try {
      // For the detail page we need the runId — query pending approvals to find it.
      const pending = await fetchPendingApprovals()
      const run = pending.find((p) => p.requestId === id)
      if (!run) {
        message.error('未找到对应的审批记录')
        return
      }
      await decideApproval(run.runId, decision)
      message.success(decision === 'approved' ? '已批准' : '已拒绝')
      load()
    } catch (err: any) {
      message.error(`操作失败：${err?.message ?? err}`)
    } finally {
      setAdvancing(false)
    }
  }

  // Whether the current status exposes an actionable advance button.
  // W8-A: pending_approval gets APPROVE/REJECT buttons (not "start apply").
  // plan_ready gets "start plan"; applying gets "start apply".
  const canAdvance =
    !!detail && ['plan_ready', 'applying'].includes(detail.statusKey)
  const canApprove = !!detail && detail.statusKey === 'pending_approval'
  const canRetry = !!detail && detail.statusKey === 'failed_retryable'

  if (error && !detail) {
    return (
      <PageContainer title="工单详情" onBack={() => navigate('/requests')}>
        <Space direction="vertical" size="large" style={{ width: '100%' }}>
          <Alert type="error" showIcon message="加载工单详情失败" description={error} />
          <Button onClick={load}>重试</Button>
        </Space>
      </PageContainer>
    )
  }

  if ((loading && !detail) || !detail) {
    return (
      <PageContainer title="工单详情" onBack={() => navigate('/requests')}>
        <div style={{ padding: '80px 0', textAlign: 'center' }}>
          <Spin size="large" />
        </div>
      </PageContainer>
    )
  }

  // The detail payload exposes resource/env/team as label/value pairs in `info`;
  // status is surfaced as the structured statusKey / statusName fields. Build a
  // lookup for the info-pair labels (Chinese).
  const infoMap: Record<string, string> = {}
  for (const { label, value } of detail.info) {
    infoMap[label] = value
  }
  const catalogItem = infoMap['资源'] ?? ''
  const env = infoMap['环境'] as Env | undefined
  const team = infoMap['团队'] ?? ''
  const statusKey = detail.statusKey

  return (
    <PageContainer
      title={`工单 ${detail.id}`}
      subTitle={`${catalogItem || '资源'}${env ? ` · ${env}` : ''}${team ? ` · ${team}` : ''}`}
      onBack={() => navigate('/requests')}
      extra={[
        <Tag key="status" color={statusKey ? statusColor[statusKey] : undefined}>
          {statusKey ? (statusLabel[statusKey] ?? detail.statusName) : detail.statusName}
        </Tag>,
      ]}
      header={{
        breadcrumb: {
          items: [
            { title: '我的工单', path: '/requests' },
            { title: '工单详情', path: `/requests/${detail.id}` },
          ],
        },
      }}
    >
      <Space direction="vertical" size="large" style={{ width: '100%' }}>
        {error && (
          <Alert type="warning" showIcon message="刷新失败（保留上次快照）" description={error} />
        )}

      <Card loading={loading}>
        <Steps
          current={detail.steps.findIndex((s) => s.status === 'process' || s.status === 'error')}
          items={detail.steps.map((s) => ({ title: s.title, status: s.status, description: s.description }))}
        />
        {canAdvance && (
          <Space style={{ marginTop: 16 }}>
            <Button type="primary" loading={advancing} onClick={handleAdvance}>
              {detail.statusKey === 'plan_ready' ? '启动 Plan' : '启动 Apply'}
            </Button>
          </Space>
        )}
        {canApprove && (
          <Space style={{ marginTop: 16 }}>
            <Popconfirm title="确认批准该工单？" onConfirm={() => handleApprove('approved')} okText="批准" cancelText="取消">
              <Button type="primary" loading={advancing}>审批通过</Button>
            </Popconfirm>
            <Popconfirm title="确认拒绝该工单？" onConfirm={() => handleApprove('rejected')} okText="拒绝" cancelText="取消" okButtonProps={{ danger: true }}>
              <Button danger loading={advancing}>驳回</Button>
            </Popconfirm>
            <Text type="secondary">等待审批：批准后自动进入 Apply</Text>
          </Space>
        )}
        {canRetry && (
          <Space style={{ marginTop: 16 }}>
            <Popconfirm title="确认重试该工单？" onConfirm={handleAdvance} okText="重试" cancelText="取消">
              <Button type="primary" loading={advancing}>重试</Button>
            </Popconfirm>
            <Text type="secondary">工单执行失败，可重试重新执行</Text>
          </Space>
        )}
      </Card>

      <Row gutter={16}>
        <Col span={12}>
          <Card title="工单信息">
            <Descriptions column={1}>
              <Descriptions.Item label="工单号">{detail.id}</Descriptions.Item>
              <Descriptions.Item label="资源">{catalogItem}</Descriptions.Item>
              <Descriptions.Item label="环境">
                <Tag color={env ? envColor[env] : undefined}>{env}</Tag>
              </Descriptions.Item>
              <Descriptions.Item label="团队">{team}</Descriptions.Item>
              <Descriptions.Item label="状态">
                <Tag color={statusKey ? statusColor[statusKey] : undefined}>
                  {statusKey ? (statusLabel[statusKey] ?? detail.statusName) : detail.statusName}
                </Tag>
              </Descriptions.Item>
            </Descriptions>
          </Card>
        </Col>
        <Col span={12}>
          <Card title="状态时间线">
            <Timeline
              items={detail.timeline.map((t) => ({
                color: t.color,
                children: (
                  <Text>
                    <strong>{t.content}</strong>
                    {t.detail ? (
                      <pre style={{ whiteSpace: 'pre-wrap', margin: '4px 0 0', maxHeight: 260, overflow: 'auto', fontSize: 12 }}>
                        {t.detail}
                      </pre>
                    ) : null}
                    <br />
                    <Text type="secondary">{t.time}</Text>
                  </Text>
                ),
              }))}
            />
          </Card>
        </Col>
      </Row>

      <Card title="表单参数">
        {Object.keys(detail.formValues).length > 0 ? (
          <Descriptions column={1}>
            {Object.entries(
              // Sensitive display rule (D51): password-declared fields (and any
              // sealed/scrubbed marker values) render as 已隐藏 — the plaintext
              // never reaches the screen. Pure logic lives in sensitiveFields.ts.
              displayFormValues(formSchema, detail.formValues),
            ).map(([name, value]) => (
              <Descriptions.Item key={name} label={formFieldLabel(formSchema, name)}>
                {value}
              </Descriptions.Item>
            ))}
          </Descriptions>
        ) : (
          <Empty description="无表单参数" image={Empty.PRESENTED_IMAGE_SIMPLE} />
        )}
      </Card>

      <Card title="Plan Diff 摘要">
        {detail.planDiff ? (
          <pre style={{ background: '#0f1419', color: '#e6e6e6', padding: 16, borderRadius: 6, fontSize: 12, margin: 0, overflow: 'auto' }}>
{detail.planDiff}
          </pre>
        ) : (
          <Empty description="暂无 Plan 摘要（Plan 生成后将显示）" />
        )}
      </Card>
      </Space>
    </PageContainer>
  )
}
