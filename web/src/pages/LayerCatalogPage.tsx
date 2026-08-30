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
import { Alert, Button, Card, Col, Empty, Input, Modal, Row, Space, Table, Tag, Typography, message } from 'antd'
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
  // W17/W18: destroy-from-the-UI + typed high-risk confirmation
  const [destroying, setDestroying] = useState<string | null>(null)
  const [destroyTarget, setDestroyTarget] = useState<StackResource | null>(null)
  const [confirmName, setConfirmName] = useState('')
  const openDestroy = destroyTarget !== null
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
      // 下游依赖阻断等信息直接展示（后端 failed_precondition 文案）
      message.error({ content: `销毁失败：${err?.message ?? err}`, duration: 8 })
    } finally {
      setDestroying(null)
      setDestroyTarget(null)
      setConfirmName('')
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
        <Button danger size="small" onClick={() => setDestroyTarget(record)}>销毁</Button>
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
      {/* W18: 高危销毁确认 —— 输入组件名解锁（GitHub 删除仓库同款模式）。
          Phase 2 将叠加管理员短信 OTP（见 openspec §32 设计）。 */}
      <Modal
        title={<span style={{ color: '#cf1322' }}>高危操作：销毁资源</span>}
        open={openDestroy}
        onCancel={() => { setDestroyTarget(null); setConfirmName('') }}
        footer={[
          <Button key="cancel" onClick={() => { setDestroyTarget(null); setConfirmName('') }}>取消</Button>,
          <Button
            key="destroy"
            danger
            type="primary"
            loading={destroying === destroyTarget?.id}
            disabled={confirmName !== destroyTarget?.component}
            onClick={() => destroyTarget && handleDestroy(destroyTarget)}
          >
            确认销毁
          </Button>,
        ]}
      >
        {destroyTarget && (
          <>
            <Alert
              type="error"
              showIcon
              message={`将执行 terraform destroy：${destroyTarget.component}（${destroyTarget.env}）`}
              description="云上资源将被真实删除，不可恢复。若存在下游依赖，平台会阻断并提示先销毁下游。"
              style={{ marginBottom: 16 }}
            />
            <Text type="secondary" style={{ display: 'block', marginBottom: 8 }}>
              请输入组件名 <Text code>{destroyTarget.component}</Text> 以确认：
            </Text>
            <Input
              value={confirmName}
              onChange={(e) => setConfirmName(e.target.value)}
              placeholder={destroyTarget.component}
            />
          </>
        )}
      </Modal>

    </Space>
  )
}
