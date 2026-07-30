// LayerCatalogPage → 资源清单 (Resource Inventory)
//
// W8-B redesign: this page now shows DEPLOYED STACKS (running resources),
// NOT catalog items. The old version re-fetched catalogItems (same as
// CatalogPage) — a redundant second catalog view. Now it calls listStacks
// to show what's actually deployed, grouped by layer.
//
// CatalogPage = "申请入口" (request entry — browse catalog, apply)
// This page  = "我有哪些资源在运行" (what's running, grouped by layer)

import { useEffect, useState } from 'react'
import { Card, Col, Empty, Row, Space, Table, Tag, Typography } from 'antd'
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

  useEffect(() => {
    setLoading(true)
    listStacks()
      .then((data) => setStacks(data))
      .catch(() => setStacks([]))
      .finally(() => setLoading(false))
  }, [])

  const columns: ColumnsType<StackResource> = [
    { title: '组件', dataIndex: 'component', key: 'component' },
    { title: '环境', dataIndex: 'env', key: 'env', render: (e) => <Tag color="blue">{e}</Tag> },
    { title: '团队', dataIndex: 'ownerTeamId', key: 'ownerTeamId', render: (t) => t ? <Tag color="purple">{t}</Tag> : '—' },
    {
      title: '状态',
      dataIndex: 'migrationStatus',
      key: 'migrationStatus',
      render: (s) => {
        const color = s === 'stable' ? 'green' : s === 'deprecated' ? 'red' : 'orange'
        return <Tag color={color}>{s || 'stable'}</Tag>
      },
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
