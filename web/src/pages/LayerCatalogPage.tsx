// LayerCatalogPage → 资源清单 (Resource Inventory)
//
// W8-B redesign: this page now shows DEPLOYED STACKS (running resources),
// NOT catalog items. The old version re-fetched catalogItems (same as
// CatalogPage) — a redundant second catalog view. Now it calls listStacks
// to show what's actually deployed, grouped by layer.
//
// CatalogPage = "申请入口" (request entry — browse catalog, apply)
// This page  = "我有哪些资源在运行" (what's running, grouped by layer)

import { destroyStack, listTeams } from '../api'
import { migrationStatusLabels, migrationStatusToKey } from '../enums'
import { useEffect, useState } from 'react'
import { Alert, Button, Card, Col, Empty, Popconfirm, Row, Space, Table, Tag, Typography, message } from 'antd'
import type { ColumnsType } from 'antd/es/table'
import { listStacks, type StackResource } from '../api'

const { Text, Paragraph } = Typography

interface LayerConfig {
  key: string
  title: string
  color: string
  desc: string
}

const layerConfigs: LayerConfig[] = [
  { key: 'global', title: '全局层 (Global)', color: '#1677ff', desc: 'VPC、SLB、NAT 等环境级共享资源' },
  { key: 'middleware', title: '中间件层 (Middleware)', color: '#722ed1', desc: 'Redis、Kafka 等共享中间件集群' },
  { key: 'application', title: '应用层 (Application)', color: '#52c41a', desc: '业务自有资源（RDS/ECS）' },
]

export default function LayerCatalogPage() {
  const [stacks, setStacks] = useState<StackResource[]>([])
  const [loading, setLoading] = useState(false)
  // W13 F8: a failed listStacks must NOT render as "暂无已部署资源" — that
  // tells the user nothing is deployed when the RPC actually failed.
  const [loadError, setLoadError] = useState('')
  // W17: destroy-from-the-UI
  const [destroying, setDestroying] = useState<string | null>(null)
  const load = () => {
    setLoading(true)
    listStacks()
      .then((data) => {
        setStacks(data)
        setLoadError('')
      })
      .catch((err) => {
        setStacks([])
        setLoadError(String(err?.message ?? err))
      })
      .finally(() => setLoading(false))
  }
  const handleDestroy = async (record: StackResource) => {
    setDestroying(record.id)
    try {
      await destroyStack(record.id)
      message.success(`已销毁 ${record.component}（${record.env}）`)
      load()
    } catch (err: any) {
      message.error(`销毁失败：${err?.message ?? err}`)
    } finally {
      setDestroying(null)
    }
  }

  useEffect(() => {
    setLoading(true)
    listStacks()
      .then((data) => {
        setStacks(data)
        setLoadError('')
      })
      .catch((err) => {
        setStacks([])
        setLoadError(String(err?.message ?? err))
      })
      .finally(() => setLoading(false))
  }, [])

  // W13 F6: team NAME instead of the raw snowflake id.
  const [teamNames, setTeamNames] = useState<Record<string, string>>({})
  useEffect(() => {
    listTeams()
      .then((ts) => setTeamNames(Object.fromEntries(ts.map((t) => [t.id, t.name]))))
      .catch(() => {})
  }, [])

  const columns: ColumnsType<StackResource> = [
    { title: '组件', dataIndex: 'component', key: 'component' },
    { title: '环境', dataIndex: 'env', key: 'env', render: (e) => <Tag color="blue">{e}</Tag> },
    { title: '团队', dataIndex: 'ownerTeamId', key: 'ownerTeamId', render: (t) => t ? <Tag color="purple">{teamNames[t] ?? t}</Tag> : '—' },
    {
      title: '状态',
      dataIndex: 'migrationStatus',
      key: 'migrationStatus',
      render: (s) => {
        const key = migrationStatusToKey(s)
        const color = key === 'STABLE' ? 'green' : key === 'DEPRECATED' ? 'red' : 'orange'
        return <Tag color={color}>{migrationStatusLabels[key] ?? String(s)}</Tag>
      },
    },
    {
      title: '操作',
      key: 'action',
      width: 90,
      render: (_, record) => (
        <Popconfirm
          title={`确认销毁 ${record.component}（${record.env}）的云上资源？`}
          description="将执行 terraform destroy，资源不可恢复；请先销毁依赖它的下游资源。"
          okText="销毁"
          okButtonProps={{ danger: true }}
          cancelText="取消"
          onConfirm={() => handleDestroy(record)}
        >
          <Button danger size="small" loading={destroying === record.id}>销毁</Button>
        </Popconfirm>
      ),
    },
    {
      title: '提交',
      dataIndex: 'pinnedCommit',
      key: 'pinnedCommit',
      render: (c: string) => (c ? <Text code>{c.substring(0, 8)}</Text> : '—'),
      width: 100,
    },
  ]

  return (
    <Space direction="vertical" size="large" style={{ width: '100%' }}>
      {loadError ? (
        <Alert
          type="error"
          showIcon
          message="加载已部署资源失败"
          description={loadError}
        />
      ) : null}
      <Card size="small">
        <Paragraph type="secondary" style={{ margin: 0 }}>
          资源清单：展示当前已部署的 Stack（运行中的资源实例），按层分组。
          申请新资源请到 <Text strong>资源目录</Text> 页面。
        </Paragraph>
      </Card>

      {stacks.length === 0 && !loading ? (
        <Empty description="暂无已部署资源。提交申请工单并完成审批 + Apply 后，资源会出现在这里。" />
      ) : (
        <Row gutter={16}>
          {layerConfigs.map((cfg) => {
            const layerStacks = stacks.filter((s) => s.layer === cfg.key)
            return (
              <Col span={8} key={cfg.key}>
                <Card
                  title={
                    <Space>
                      <span style={{ display: 'inline-block', width: 10, height: 10, borderRadius: 2, background: cfg.color }} />
                      {cfg.title}
                      <Tag>{layerStacks.length}</Tag>
                    </Space>
                  }
                >
                  <Paragraph type="secondary" style={{ fontSize: 12, minHeight: 44 }}>
                    {cfg.desc}
                  </Paragraph>
                  <Table<StackResource>
                    rowKey="id"
                    size="small"
                    loading={loading}
                    dataSource={layerStacks}
                    columns={columns}
                    pagination={false}
                    scroll={{ y: 280 }}
                    locale={{ emptyText: <span style={{ fontSize: 12, color: '#999' }}>本层暂无部署资源</span> }}
                  />
                </Card>
              </Col>
            )
          })}
        </Row>
      )}
    </Space>
  )
}
