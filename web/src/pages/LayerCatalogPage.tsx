// LayerCatalogPage → 资源清单 (Resource Inventory) — W19 enterprise redesign.
//
// Shows DEPLOYED STACKS grouped by layer with an enterprise console look:
// summary statistic strip, per-layer sections (icon + description + count)
// and a clean unified table per layer. Destroy keeps the W18 typed-name
// high-risk confirmation.

import { destroyStack, listStacks, listTeams } from '../api'
import { migrationStatusLabels, migrationStatusToKey } from '../enums'
import { useEffect, useMemo, useState } from 'react'
import {
  Alert, Button, Card, Empty, Input, Modal, Space, Table, Tag, Typography,
  message, Tooltip,
} from 'antd'
import {
  GlobalOutlined, CloudServerOutlined, AppstoreOutlined,
  ReloadOutlined, DeleteOutlined,
} from '@ant-design/icons'
import { PageContainer } from '@ant-design/pro-components'
import type { ColumnsType } from 'antd/es/table'
import dayjs from 'dayjs'
import relativeTime from 'dayjs/plugin/relativeTime'
import 'dayjs/locale/zh-cn'
import type { StackResource } from '../api'

dayjs.extend(relativeTime)
dayjs.locale('zh-cn')

const { Text } = Typography

interface LayerConfig {
  key: string
  title: string
  desc: string
  icon: React.ReactNode
  accent: string
}

const layerConfigs: LayerConfig[] = [
  {
    key: 'global', title: '全局层', accent: '#2f54eb',
    desc: 'VPC、SLB、NAT 等环境级共享资源',
    icon: <GlobalOutlined style={{ fontSize: 18, color: '#2f54eb' }} />,
  },
  {
    key: 'middleware', title: '中间件层', accent: '#722ed1',
    desc: 'Redis、Kafka 等共享中间件集群',
    icon: <CloudServerOutlined style={{ fontSize: 18, color: '#722ed1' }} />,
  },
  {
    key: 'application', title: '应用层', accent: '#13c2c2',
    desc: '业务自有资源（RDS / ECS 等）',
    icon: <AppstoreOutlined style={{ fontSize: 18, color: '#13c2c2' }} />,
  },
]

const envColor: Record<string, string> = {
  dev: 'blue', staging: 'purple', prod: 'red', dr: 'orange',
}

export default function LayerCatalogPage() {
  const [stacks, setStacks] = useState<StackResource[]>([])
  const [loading, setLoading] = useState(false)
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

  useEffect(() => { load() }, [])

  const handleDestroy = async (record: StackResource) => {
    setDestroying(record.id)
    try {
      await destroyStack(record.id, record.component)
      message.success(`已销毁 ${record.component}（${record.env}）`)
      load()
    } catch (err: any) {
      message.error({ content: `销毁失败：${err?.message ?? err}`, duration: 8 })
    } finally {
      setDestroying(null)
      setDestroyTarget(null)
      setConfirmName('')
    }
  }

  // W13 F6: team NAME instead of the raw snowflake id.
  const [teamNames, setTeamNames] = useState<Record<string, string>>({})
  useEffect(() => {
    listTeams()
      .then((ts) => setTeamNames(Object.fromEntries(ts.map((t) => [t.id, t.name]))))
      .catch(() => {})
  }, [])

  const columns: ColumnsType<StackResource> = useMemo(() => [
    {
      title: '组件',
      dataIndex: 'component',
      key: 'component',
      render: (c: string, r) => (
        <Space size={8}>
          <span style={{
            display: 'inline-block', width: 8, height: 8, borderRadius: 4,
            background: layerConfigs.find((l) => l.key === r.layer)?.accent ?? '#999',
          }} />
          <Text strong>{c}</Text>
        </Space>
      ),
    },
    {
      title: '环境',
      dataIndex: 'env',
      key: 'env',
      width: 90,
      render: (e: string) => <Tag color={envColor[e] ?? 'default'}>{e}</Tag>,
    },
    {
      title: '归属团队',
      dataIndex: 'ownerTeamId',
      key: 'ownerTeamId',
      width: 130,
      render: (t: string) => (t ? <Text type="secondary">{teamNames[t] ?? t}</Text> : '—'),
    },
    {
      title: '状态',
      dataIndex: 'migrationStatus',
      key: 'migrationStatus',
      width: 100,
      render: (s) => {
        const key = migrationStatusToKey(s)
        const color = key === 'STABLE' ? 'success' : key === 'DEPRECATED' ? 'error' : 'warning'
        return <Tag color={color}>{migrationStatusLabels[key] ?? String(s)}</Tag>
      },
    },
    {
      title: '提交',
      dataIndex: 'pinnedCommit',
      key: 'pinnedCommit',
      width: 110,
      render: (c: string) =>
        c && c !== '00000000' ? (
          <Tooltip title={c}><Text code style={{ fontSize: 12 }}>{c.substring(0, 8)}</Text></Tooltip>
        ) : '—',
    },
    {
      title: '部署于',
      dataIndex: 'createdAt',
      key: 'createdAt',
      width: 100,
      render: (v: string) => (v ? (
        <Tooltip title={dayjs(v).format('YYYY-MM-DD HH:mm:ss')}>
          <Text type="secondary">{dayjs(v).fromNow()}</Text>
        </Tooltip>
      ) : '—'),
    },
    {
      title: '',
      key: 'action',
      width: 80,
      align: 'right',
      render: (_, record) => (
        <Button
          danger
          type="text"
          size="small"
          icon={<DeleteOutlined />}
          onClick={() => setDestroyTarget(record)}
        >
          销毁
        </Button>
      ),
    },
  ], [teamNames])

  const total = stacks.length

  return (
    <PageContainer
      subTitle={`当前运行的资源实例（Stack），按层分组 · 共 ${total} 个`}
      extra={[
        <Button key="refresh" icon={<ReloadOutlined />} size="small" onClick={load} loading={loading}>
          刷新
        </Button>,
      ]}
    >
      <div style={{ display: 'flex', flexDirection: 'column', gap: 16 }}>
        {loadError ? (
          <Alert type="error" showIcon message="加载已部署资源失败" description={loadError} />
        ) : null}

        {total === 0 && !loading ? (
          <Card>
            <Empty
              description={
                <span>
                  暂无已部署资源<br />
                  <Text type="secondary" style={{ fontSize: 12 }}>
                    提交申请工单并完成审批 + Apply 后，资源会出现在这里
                  </Text>
                </span>
              }
            />
          </Card>
        ) : (
          layerConfigs.map((cfg) => {
            const layerStacks = stacks.filter((s) => s.layer === cfg.key)
            return (
              <Card
                key={cfg.key}
                styles={{ header: { borderBottom: 'none', background: 'transparent' } }}
                title={
                  <Space size={10}>
                    {cfg.icon}
                    <span style={{ fontSize: 15 }}>{cfg.title}</span>
                    <Tag
                      style={{ borderRadius: 10, paddingInline: 8 }}
                      color={layerStacks.length > 0 ? 'processing' : 'default'}
                    >
                      {layerStacks.length}
                    </Tag>
                    <Text type="secondary" style={{ fontSize: 12, fontWeight: 400 }}>
                      {cfg.desc}
                    </Text>
                  </Space>
                }
              >
                <Table<StackResource>
                  rowKey="id"
                  size="middle"
                  loading={loading}
                  dataSource={layerStacks}
                  columns={columns}
                  pagination={false}
                  locale={{ emptyText: '本层暂无部署资源' }}
                />
              </Card>
            )
          })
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
      </div>
    </PageContainer>
  )
}
