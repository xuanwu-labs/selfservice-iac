import { fetchCatalogItems, listTeams } from '../api'
import { useCallback, useEffect, useMemo, useState } from 'react'
import { Button, Card, Empty, Popconfirm, Space, Table, Tag, message } from 'antd'
import { PageContainer } from '@ant-design/pro-components'
import type { ColumnsType } from 'antd/es/table'
import { useNavigate } from 'react-router-dom'
import { cancelRequest, fetchRequests, type Env, type IaCRequest, type RequestStatus } from '../api'
import { isTerminalStatus } from '../requestStatus'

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

type TabKey = 'all' | 'pending' | 'in_progress' | 'done'

export default function RequestsPage() {
  const [requests, setRequests] = useState<IaCRequest[]>([])
  const [loading, setLoading] = useState(false)
  const [tab, setTab] = useState<TabKey>('all')
  const navigate = useNavigate()

  // load: fetch the request list. Wrapped in useCallback so the polling effect
  // can keep a stable reference. Swallows errors so the 5s interval never
  // surfaces an uncaught rejection in the console on transient backend hiccups.
  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await fetchRequests()
      setRequests(data)
    } catch {
      // keep stale data; the table stays on the last successful snapshot.
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
    // P1-1: poll every 5s so the list reflects backend status transitions
    // (code_generated → plan_ready → pending_approval → applying → completed)
    // without a manual refresh.
    const timer = setInterval(load, 5000)
    return () => clearInterval(timer)
  }, [load])

  // Terminal statuses — cancel is only valid for non-terminal requests.
  // isTerminalStatus mirrors the backend state machine's terminalStates; the
  // old inline array used the dead UI keys 'completed'/'failed', so
  // succeeded/failed_terminal rows wrongly kept a cancel button (the backend
  // rejected every click). Colors/labels below already cover BOTH key sets
  // (statusToKey's canonical keys and the legacy aliases), so no change there.

  const handleCancel = async (id: string) => {
    try {
      await cancelRequest(id, 'cancelled by user from requests list')
      message.success('工单已取消')
      load()
    } catch (err: any) {
      message.error(`取消失败：${err?.message ?? err}`)
    }
  }

  const counts = useMemo(
    () => ({
      all: requests.length,
      pending: requests.filter((r) => r.status === 'pending_approval').length,
      in_progress: requests.filter((r) => ['submitted', 'generating', 'code_generated', 'planning', 'plan_ready', 'applying', 'reconciling', 'waiting_manual'].includes(r.status)).length,
      done: requests.filter((r) => ['completed', 'succeeded', 'failed', 'failed_retryable', 'failed_terminal', 'rejected', 'cancelled'].includes(r.status)).length,
    }),
    [requests],
  )

  const filtered = useMemo(() => {
    switch (tab) {
      case 'pending':
        return requests.filter((r) => r.status === 'pending_approval')
      case 'in_progress':
        return requests.filter((r) => ['submitted', 'generating', 'code_generated', 'planning', 'plan_ready', 'applying', 'reconciling', 'waiting_manual'].includes(r.status))
      case 'done':
        return requests.filter((r) => ['completed', 'succeeded', 'failed', 'failed_retryable', 'failed_terminal', 'rejected', 'cancelled'].includes(r.status))
      default:
        return requests
    }
  }, [requests, tab])

  // W13 F6: users read NAMES, not snowflake IDs. Look up catalog item and
  // team names once (failures degrade to the raw ID).
  const [catalogNames, setCatalogNames] = useState<Record<string, string>>({})
  const [teamNames, setTeamNames] = useState<Record<string, string>>({})
  useEffect(() => {
    fetchCatalogItems()
      .then((items) => setCatalogNames(Object.fromEntries(items.map((i) => [i.id, i.name]))))
      .catch(() => {})
    listTeams()
      .then((ts) => setTeamNames(Object.fromEntries(ts.map((t) => [t.id, t.name]))))
      .catch(() => {})
  }, [])

  const columns: ColumnsType<IaCRequest> = [
    { title: '工单号', dataIndex: 'id', key: 'id' },
    { title: '资源', dataIndex: 'catalogItem', key: 'catalogItem', render: (id: string) => catalogNames[id] ?? id },
    { title: '环境', dataIndex: 'env', key: 'env', render: (e: Env) => <Tag color={envColor[e]}>{e}</Tag> },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s: RequestStatus) => <Tag color={statusColor[s]}>{statusLabel[s]}</Tag>,
    },
    { title: '团队', dataIndex: 'team', key: 'team', render: (id: string) => teamNames[id] ?? id },
    { title: '创建时间', dataIndex: 'createdAt', key: 'createdAt', render: (v: string) => (v ? new Date(v).toLocaleString() : '—') },
    {
      title: '操作',
      key: 'action',
      render: (_, record) => (
        <Space>
          <Button type="link" onClick={() => navigate(`/requests/${record.id}`)}>详情</Button>
          {record.status === 'pending_approval' && (
            <Button type="link" onClick={() => navigate('/approvals')}>审批</Button>
          )}
          {record.status === 'plan_ready' && (
            <Button type="link" onClick={() => navigate(`/requests/${record.id}`)}>Plan</Button>
          )}
          {!isTerminalStatus(record.status) && (
            <Popconfirm
              title="确认取消该工单？"
              description="取消后工单进入终态，无法继续推进。"
              okText="取消工单"
              okButtonProps={{ danger: true }}
              cancelText="作罢"
              onConfirm={() => handleCancel(record.id)}
            >
              <Button type="link" danger>取消</Button>
            </Popconfirm>
          )}
        </Space>
      ),
    },
  ]

  return (
    <PageContainer
      subTitle="跟踪申请、审批与执行进度"
      tabActiveKey={tab}
      onTabChange={(k) => setTab(k as TabKey)}
      tabList={[
        { key: 'all', tab: `全部 (${counts.all})` },
        { key: 'pending', tab: `待审批 (${counts.pending})` },
        { key: 'in_progress', tab: `进行中 (${counts.in_progress})` },
        // The bucket holds every terminal status (succeeded, failed, rejected,
        // cancelled); "已完成" read as "all of these succeeded".
        { key: 'done', tab: `已结束 (${counts.done})` },
      ]}
    >
      <Card variant="borderless">
        <Table<IaCRequest>
          rowKey="id"
          loading={loading}
          dataSource={filtered}
          columns={columns}
          pagination={{ pageSize: 10 }}
          locale={{
            emptyText: <Empty description="暂无工单，请从服务目录申请资源" />,
          }}
        />
      </Card>
    </PageContainer>
  )
}
