import { listTeams } from '../api'
import { catalogStatusLabels, nonRequestableCatalogStatuses } from '../enums'
import { useEffect, useMemo, useState } from 'react'
import { Card, Col, Empty, Row, Select, Space, Statistic, Table, Tag, Button, Typography, message } from 'antd'
import { PageContainer } from '@ant-design/pro-components'
import type { ColumnsType } from 'antd/es/table'
import { useNavigate } from 'react-router-dom'
import {
  AppstoreOutlined, DatabaseOutlined, CloudServerOutlined, HddOutlined,
  DeploymentUnitOutlined, ApiOutlined,
} from '@ant-design/icons'
import { fetchCatalogItems, listCatalogCategories, type CatalogCategoryDef, type CatalogItem, type CatalogStatus } from '../api'
import RequestFormModal from '../components/RequestFormModal'

const { Text } = Typography

// categoryLabels is now populated dynamically from the backend (catalog_categories
// table). Fallback to the slug itself when no display name is found.
const fallbackLabel = (slug: string): string => slug

// W19: category stat-card icons (cycled by position; purely visual).
const categoryIcons = [
  <DatabaseOutlined style={{ color: '#13c2c2' }} />,
  <CloudServerOutlined style={{ color: '#722ed1' }} />,
  <DeploymentUnitOutlined style={{ color: '#52c41a' }} />,
  <HddOutlined style={{ color: '#fa8c16' }} />,
  <ApiOutlined style={{ color: '#eb2f96' }} />,
]

// W13 F2: status keys are the proto enum names (enums.ts) — the old string
// keys ('published' never existed, values were numeric "2") never matched.
const statusColor: Record<string, string> = {
  ACTIVE: 'green',
  DRAFT: 'orange',
  DEPRECATED: 'red',
  ARCHIVED: 'default',
  BLOCKED: 'red',
  UNKNOWN: 'default',
}

export default function CatalogPage() {
  const [items, setItems] = useState<CatalogItem[]>([])
  const [loading, setLoading] = useState(false)
  const [category, setCategory] = useState<string>('all')
  const [categories, setCategories] = useState<CatalogCategoryDef[]>([])
  const [modalOpen, setModalOpen] = useState(false)
  const [activeItem, setActiveItem] = useState<CatalogItem | null>(null)
  const navigate = useNavigate()

  // Build a label map from the dynamically-fetched categories. Falls back to
  // the slug itself when no display name is found (e.g. legacy data).
  const categoryLabelMap = useMemo(() => {
    const m: Record<string, string> = {}
    for (const c of categories) m[c.logicalId] = c.displayName
    return m
  }, [categories])

  useEffect(() => {
    setLoading(true)
    fetchCatalogItems()
      .then((data) => setItems(data))
      .catch((err) => message.error(`加载目录失败：${err?.message ?? err}`))
      .finally(() => setLoading(false))
    listCatalogCategories().then(setCategories).catch(() => {})
  }, [])

  const filtered = useMemo(
    () => (category === 'all' ? items : items.filter((i) => i.category === category)),
    [items, category],
  )

  // W8: dynamic category stats — count items per category from the live list
  // (was hardcoded to database/compute/network only).
  const categoryStats = useMemo(() => {
    const m: Record<string, number> = {}
    for (const c of categories) {
      m[c.logicalId] = items.filter((i) => i.category === c.logicalId).length
    }
    return m
  }, [items, categories])

  const openRequest = (item: CatalogItem) => {
    setActiveItem(item)
    setModalOpen(true)
  }

  // W14: team NAME instead of the raw snowflake id (same as RequestsPage).
  const [teamNames, setTeamNames] = useState<Record<string, string>>({})
  useEffect(() => {
    listTeams()
      .then((ts) => setTeamNames(Object.fromEntries(ts.map((t) => [t.id, t.name]))))
      .catch(() => {})
  }, [])

  const columns: ColumnsType<CatalogItem> = [
    { title: '名称', dataIndex: 'name', key: 'name' },
    {
      title: '分类',
      dataIndex: 'category',
      key: 'category',
      render: (c: string) => <Tag>{categoryLabelMap[c] || fallbackLabel(c)}</Tag>,
      filters: categories.map((c) => ({ text: c.displayName, value: c.logicalId })),
      onFilter: (value, record) => record.category === value,
    },
    { title: '分层', dataIndex: 'layer', key: 'layer' },
    { title: '归属团队', dataIndex: 'owner', key: 'owner', render: (id: string) => teamNames[id] ?? id },
    {
      title: '状态',
      dataIndex: 'status',
      key: 'status',
      render: (s: string) => <Tag color={statusColor[s] ?? 'default'}>{catalogStatusLabels[s] ?? s}</Tag>,
    },
    {
      title: '操作',
      key: 'action',
      render: (_, record) => (
        <Button type="link" disabled={nonRequestableCatalogStatuses.has(record.status)} onClick={() => openRequest(record)}>
          申请
        </Button>
      ),
    },
  ]

  return (
    <PageContainer subTitle="浏览并申请基础设施模块">
      <Space direction="vertical" size="large" style={{ width: '100%' }}>
        <Row gutter={[16, 16]}>
          <Col xs={12} sm={8} md={6} lg={4}>
            <Card variant="borderless" style={{ background: 'linear-gradient(135deg,#2f54eb14,#2f54eb05)' }}>
              <Statistic
                title={<span style={{ fontSize: 13 }}>目录总数</span>}
                value={items.length}
                prefix={<AppstoreOutlined style={{ color: '#2f54eb', marginRight: 6 }} />}
                valueStyle={{ fontWeight: 700 }}
              />
            </Card>
          </Col>
          {categories.map((c, i) => (
            <Col xs={12} sm={8} md={6} lg={4} key={c.logicalId}>
              <Card variant="borderless">
                <Statistic
                  title={<span style={{ fontSize: 13 }}>{c.displayName}</span>}
                  value={categoryStats[c.logicalId] || 0}
                  prefix={<span style={{ marginRight: 6 }}>{categoryIcons[i % categoryIcons.length]}</span>}
                  valueStyle={{ fontWeight: 600 }}
                />
              </Card>
            </Col>
          ))}
        </Row>

        <Card
          title="目录列表"
          extra={
            <Space>
              <Text type="secondary">分类筛选：</Text>
              <Select
                value={category}
                onChange={(v) => setCategory(v)}
                style={{ width: 160 }}
                options={[
                  { value: 'all', label: '全部' },
                  ...categories.map((c) => ({ value: c.logicalId, label: c.displayName })),
                ]}
              />
            </Space>
          }
        >
          <Table<CatalogItem>
            rowKey="id"
            loading={loading}
            dataSource={filtered}
            columns={columns}
            pagination={{ pageSize: 10 }}
            locale={{
              emptyText: <Empty description="请先注册模块并发布到服务目录" />,
            }}
          />
        </Card>

        <RequestFormModal
          open={modalOpen}
          catalogItem={activeItem}
          onCancel={() => setModalOpen(false)}
          onSubmit={(requestId) => {
            // P1-4: redirect to the requests list so the user can watch the new
            // ticket advance. The detail / list pages poll every 5s, so the row
            // appears within seconds.
            message.success(`工单已提交（${requestId}），正在跳转到我的工单`)
            navigate('/requests')
          }}
        />
      </Space>
    </PageContainer>
  )
}
