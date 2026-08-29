import { approvalRunStatusLabels } from '../enums'
import { useCallback, useEffect, useState } from 'react'
import { Badge, Button, Card, Empty, Popconfirm, Space, Table, Tag, message } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { useNavigate } from 'react-router-dom'
import { decideApproval, fetchPendingApprovals, type PendingApproval } from '../api'

export default function ApprovalPage() {
  const [items, setItems] = useState<PendingApproval[]>([])
  const [loading, setLoading] = useState(false)
  const navigate = useNavigate()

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
    { title: '审批状态', dataIndex: 'status', key: 'status', render: (s) => {
        const color = s === 'APPROVED' ? 'green' : s === 'REJECTED' ? 'red' : 'orange'
        return <Tag color={color}>{approvalRunStatusLabels[s] ?? s}</Tag>
      } },
    { title: '发起时间', dataIndex: 'startedAt', key: 'startedAt', render: (v: string) => (v ? new Date(v).toLocaleString() : '—') },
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
    <Card
      title={
        <Badge count={items.length} offset={[12, 0]}>
          <span>待审批工单</span>
        </Badge>
      }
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
  )
}
