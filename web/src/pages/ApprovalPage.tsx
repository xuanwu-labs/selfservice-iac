import { approvalRunStatusLabels, approvalRunStatusToKey } from '../enums'
import { useCallback, useEffect, useState } from 'react'
import { Badge, Button, Card, Empty, Popconfirm, Space, Table, Tag, Typography, message } from 'antd'
import { ReloadOutlined } from '@ant-design/icons'
import { PageContainer } from '@ant-design/pro-components'
import type { ColumnsType } from 'antd/es/table'
import { useNavigate } from 'react-router-dom'
import { decideApproval, fetchCatalogItems, fetchPendingApprovals, fetchRequests, type PendingApproval } from '../api'

const { Text } = Typography

export default function ApprovalPage() {
  const [items, setItems] = useState<PendingApproval[]>([])
  const [loading, setLoading] = useState(false)
  // W15: resource name + env per pending request (was bare requestId+time).
  const [requestMeta, setRequestMeta] = useState<Record<string, { catalogItem: string; env: string }>>({})
  const [catalogNames, setCatalogNames] = useState<Record<string, string>>({})
  const navigate = useNavigate()

  useEffect(() => {
    fetchRequests()
      .then((reqs) => {
        const meta: Record<string, { catalogItem: string; env: string }> = {}
        for (const r of reqs) meta[r.id] = { catalogItem: r.catalogItem, env: r.env }
        setRequestMeta(meta)
      })
      .catch(() => {})
    fetchCatalogItems()
      .then((items2) => setCatalogNames(Object.fromEntries(items2.map((i) => [i.id, i.name]))))
      .catch(() => {})
  }, [])

  const load = useCallback(async () => {
    setLoading(true)
    try {
      const data = await fetchPendingApprovals()
      setItems(data)
    } catch {
      // keep stale list on transient error
    } finally {
      setLoading(false)
    }
  }, [])

  useEffect(() => {
    load()
  }, [load])

  // W8-A fix: use runId (approval_runs.id) for the DecideApproval RPC.
  const handleDecide = async (runId: string, requestId: string, decision: 'approve' | 'reject') => {
    setItems((prev) => prev.filter((it) => it.runId !== runId))
    try {
      await decideApproval(runId, decision === 'approve' ? 'approved' : 'rejected')
      message.success(`已${decision === 'approve' ? '批准' : '拒绝'}工单 ${requestId}`)
    } catch (err: any) {
      message.error(`操作失败：${err?.message ?? err}`)
    } finally {
      load()
    }
  }

  const columns: ColumnsType<PendingApproval> = [
    { title: '工单号', dataIndex: 'requestId', key: 'requestId' },
    {
      title: '资源',
      key: 'resource',
      render: (_, r) => {
        const meta = requestMeta[r.requestId]
        const name = meta ? (catalogNames[meta.catalogItem] ?? meta.catalogItem) : ''
        return name ? <Tag color="blue">{name}</Tag> : '—'
      },
    },
    {
      title: '环境',
      key: 'env',
      render: (_, r) => {
        const env = requestMeta[r.requestId]?.env
        return env ? <Tag>{env}</Tag> : '—'
      },
    },
    { title: '审批状态', dataIndex: 'status', key: 'status', render: (s) => {
        // W17 fix: numeric enum arrives as "1" — normalize to the key first.
        const key = approvalRunStatusToKey(s)
        const color = key === 'APPROVED' ? 'green' : key === 'REJECTED' ? 'red' : 'orange'
        return <Tag color={color}>{approvalRunStatusLabels[key] ?? s}</Tag>
      } },
    {
      title: '操作',
      key: 'action',
      width: 280,
      render: (_, record) => (
        <Space>
          <Popconfirm title="确认批准该工单？" onConfirm={() => handleDecide(record.runId, record.requestId, 'approve')} okText="批准" cancelText="取消">
            <Button type="primary" size="small">批准</Button>
          </Popconfirm>
          <Popconfirm title="确认拒绝该工单？" onConfirm={() => handleDecide(record.runId, record.requestId, 'reject')} okText="拒绝" cancelText="取消" okButtonProps={{ danger: true }}>
            <Button danger size="small">拒绝</Button>
          </Popconfirm>
          <Button type="link" size="small" onClick={() => navigate(`/requests/${record.requestId}`)}>查看详情</Button>
        </Space>
      ),
    },
  ]

  return (
    <PageContainer
      subTitle="待处理的资源变更申请"
      extra={[
        <Button key="refresh" icon={<ReloadOutlined />} size="small" onClick={load} loading={loading}>
          刷新
        </Button>,
      ]}
    >
      <Card
        title={
          <Space size={8}>
            <span>待审批工单</span>
            {items.length > 0 && <Badge count={items.length} style={{ backgroundColor: '#fa8c16' }} />}
          </Space>
        }
        extra={<Text type="secondary" style={{ fontSize: 13 }}>批准后工单自动进入 Apply</Text>}
      >
        <Table<PendingApproval>
          rowKey="runId"
          loading={loading}
          dataSource={items}
          columns={columns}
          pagination={{ pageSize: 10 }}
          locale={{
            emptyText: <Empty description="暂无待审批工单" />,
          }}
        />
      </Card>
    </PageContainer>
  )
}
