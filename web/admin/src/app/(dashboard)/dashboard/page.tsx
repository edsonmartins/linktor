'use client'

import { useQuery } from '@tanstack/react-query'
import { useTranslations } from 'next-intl'
import type { Accent } from '@/components/layout/nav-config'
import {
  MessageSquare,
  Users,
  Radio,
  Clock,
  TrendingUp,
  TrendingDown,
  Activity,
  Bot,
  Wifi,
  WifiOff,
  AlertTriangle,
} from 'lucide-react'
import { Header } from '@/components/layout/header'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Badge } from '@/components/ui/badge'
import { Skeleton } from '@/components/ui/skeleton'
import { Avatar } from '@/components/ui/avatar'
import { ScrollArea } from '@/components/ui/scroll-area'
import { cn, formatRelativeTime } from '@/lib/utils'
import { api } from '@/lib/api'
import { queryKeys } from '@/lib/query'
import type { Conversation, Channel, Bot as BotType, OverviewAnalytics, PaginatedResponse } from '@/types'

/**
 * Stats Card Component
 */
interface StatCardProps {
  accent?: Accent
  title: string
  value: string | number
  description?: string
  icon: React.ReactNode
  trend?: {
    value: number
    isPositive: boolean
  }
}

function StatCard({ title, value, description, icon, trend, accent = 'lime' }: StatCardProps) {
  return (
    <div className="lk-stat" data-accent={accent}>
      <div className="flex items-start justify-between gap-3">
        <p className="lk-stat-label">{title}</p>
        <span className="lk-stat-icon" aria-hidden>
          {icon}
        </span>
      </div>
      <div className="lk-stat-value">{value}</div>
      {(description || trend) && (
        <div className="mt-1 flex items-center gap-2 text-xs text-muted-foreground">
          {trend && (
            <span
              className={cn(
                'flex items-center',
                trend.isPositive ? 'text-terminal-green' : 'text-terminal-coral'
              )}
            >
              {trend.isPositive ? (
                <TrendingUp className="mr-1 h-3 w-3" />
              ) : (
                <TrendingDown className="mr-1 h-3 w-3" />
              )}
              {Math.abs(trend.value)}%
            </span>
          )}
          {description && <span>{description}</span>}
        </div>
      )}
    </div>
  )
}

/**
 * Recent Conversation Item
 */
/**
 * Format duration in milliseconds to human readable string
 */
function formatDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`
  if (ms < 60000) return `${(ms / 1000).toFixed(1)}s`
  if (ms < 3600000) return `${Math.floor(ms / 60000)}min`
  return `${(ms / 3600000).toFixed(1)}h`
}

/**
 * Channel Connection Status Badge
 */
function ChannelConnectionStatusBadge({ connectionStatus }: { connectionStatus: Channel['connection_status'] }) {
  const t = useTranslations('common')
  const config = {
    connected: { variant: 'success' as const, icon: <Wifi className="h-3 w-3" />, labelKey: 'online' },
    connecting: { variant: 'warning' as const, icon: <Wifi className="h-3 w-3 animate-pulse" />, labelKey: 'connecting' },
    disconnected: { variant: 'secondary' as const, icon: <WifiOff className="h-3 w-3" />, labelKey: 'offline' },
    error: { variant: 'error' as const, icon: <AlertTriangle className="h-3 w-3" />, labelKey: 'error' },
  }
  const statusConfig = config[connectionStatus] || config.disconnected
  return (
    <Badge variant={statusConfig.variant} className="gap-1">
      {statusConfig.icon}
      {t(statusConfig.labelKey)}
    </Badge>
  )
}

/**
 * Channel Type Config
 */
const channelTypeConfig: Record<string, { color: string; bgColor: string }> = {
  webchat: { color: 'text-primary', bgColor: 'bg-primary/10' },
  whatsapp: { color: 'text-green-600 dark:text-green-400', bgColor: 'bg-green-500/10' },
  whatsapp_official: { color: 'text-green-600 dark:text-green-400', bgColor: 'bg-green-600/10' },
  telegram: { color: 'text-blue-500', bgColor: 'bg-blue-500/10' },
  sms: { color: 'text-purple-500', bgColor: 'bg-purple-500/10' },
  instagram: { color: 'text-pink-500', bgColor: 'bg-pink-500/10' },
  facebook: { color: 'text-blue-600 dark:text-blue-400', bgColor: 'bg-blue-600/10' },
  email: { color: 'text-amber-600 dark:text-amber-400', bgColor: 'bg-amber-500/10' },
  rcs: { color: 'text-orange-600 dark:text-orange-400', bgColor: 'bg-orange-500/10' },
  voice: { color: 'text-cyan-600 dark:text-cyan-400', bgColor: 'bg-cyan-500/10' },
  teams: { color: 'text-blue-700 dark:text-blue-300', bgColor: 'bg-blue-700/10' },
  slack: { color: 'text-violet-500', bgColor: 'bg-violet-500/10' },
  mattermost: { color: 'text-sky-600 dark:text-sky-400', bgColor: 'bg-sky-600/10' },
}

function ConversationItem({ conversation }: { conversation: Conversation }) {
  const t = useTranslations('dashboard')
  return (
    <div className="flex items-center gap-3 rounded-md p-3 hover:bg-secondary/50 transition-colors">
      <Avatar
        fallback={conversation.contact?.name || 'U'}
        size="sm"
        status="online"
      />
      <div className="flex-1 min-w-0">
        <div className="flex items-center justify-between gap-2">
          <p className="truncate text-sm font-medium">
            {conversation.contact?.name || t('unknown')}
          </p>
          <Badge variant={conversation.channel?.type as 'webchat' | undefined || 'info'} className="shrink-0">
            {conversation.channel?.type}
          </Badge>
        </div>
        <p className="truncate text-xs text-muted-foreground">
          {conversation.last_message?.content || t('noMessages')}
        </p>
      </div>
      <span className="text-xs text-muted-foreground shrink-0">
        {conversation.last_message_at
          ? formatRelativeTime(conversation.last_message_at)
          : '-'}
      </span>
    </div>
  )
}

/**
 * Dashboard Page
 */
export default function DashboardPage() {
  const t = useTranslations('dashboard')
  const tBots = useTranslations('bots')
  const tCommon = useTranslations('common')

  // Fetch analytics overview
  const { data: analytics, isLoading: analyticsLoading } = useQuery({
    queryKey: queryKeys.analytics.overview({ period: 'daily' }),
    queryFn: () => api.get<OverviewAnalytics>('/analytics/overview', { period: 'daily' }),
  })

  // Fetch recent conversations
  const { data: conversations, isLoading: conversationsLoading } = useQuery({
    queryKey: queryKeys.conversations.list({ limit: '5', status: 'open' }),
    queryFn: () =>
      api.getEnvelope<Conversation[]>('/conversations', {
        limit: '5',
        status: 'open',
      }),
  })

  // Fetch channels
  const { data: channelsData, isLoading: channelsLoading } = useQuery({
    queryKey: queryKeys.channels.list(),
    queryFn: () => api.get<Channel[]>('/channels'),
  })

  // Fetch active bots
  const { data: botsData, isLoading: botsLoading, isError: botsError } = useQuery({
    queryKey: queryKeys.bots.list({ status: 'active' }),
    queryFn: () => api.get<PaginatedResponse<BotType>>('/bots', { status: 'active' }),
  })

  // Fetch contacts count
  const { data: contactsData } = useQuery({
    queryKey: queryKeys.contacts.list({ limit: '1' }),
    queryFn: () => api.getEnvelope<unknown[]>('/contacts', { limit: '1' }),
  })

  const channels = channelsData || []
  const activeBotsTotal = botsData?.pagination?.total
  const activeBotsValue = botsError
    ? tCommon('notAvailable')
    : activeBotsTotal !== undefined
      ? activeBotsTotal.toLocaleString()
      : botsLoading
        ? tCommon('loading')
        : tCommon('notAvailable')
  const totalContacts = contactsData?.meta?.total_items || contactsData?.data?.length || 0

  const statsLoading = analyticsLoading

  return (
    <div className="flex flex-col h-full">
      <Header title={t('title')} />

      <ScrollArea className="flex-1">
        <div className="p-6 space-y-6">
          {/* Stats Grid */}
          <div className="grid gap-4 md:grid-cols-2 lg:grid-cols-5">
            {statsLoading ? (
              <>
                {[1, 2, 3, 4, 5].map((i) => (
                  <Card key={i}>
                    <CardHeader className="pb-2">
                      <Skeleton className="h-4 w-24" />
                    </CardHeader>
                    <CardContent>
                      <Skeleton className="h-8 w-16" />
                      <Skeleton className="mt-2 h-3 w-32" />
                    </CardContent>
                  </Card>
                ))}
              </>
            ) : (
              <>
                <StatCard
                  title={t('totalConversations')}
                  value={analytics?.total_conversations || 0}
                  description={t('thisPeriod')}
                  icon={<MessageSquare className="h-[17px] w-[17px]" />}
                  accent="lime"
                  trend={analytics?.conversations_trend ? {
                    value: Math.abs(analytics.conversations_trend),
                    isPositive: analytics.conversations_trend >= 0
                  } : undefined}
                />
                <StatCard
                  title={t('resolutionRate')}
                  value={`${((analytics?.resolution_rate || 0) * 100).toFixed(1)}%`}
                  description={t('byBot')}
                  icon={<Bot className="h-[17px] w-[17px]" />}
                  accent="teal"
                  trend={analytics?.resolution_trend ? {
                    value: Math.abs(analytics.resolution_trend),
                    isPositive: analytics.resolution_trend >= 0
                  } : undefined}
                />
                <StatCard
                  title={t('totalContacts')}
                  value={totalContacts.toLocaleString()}
                  description={t('inDatabase')}
                  icon={<Users className="h-[17px] w-[17px]" />}
                  accent="violet"
                />
                <StatCard
                  title={tBots('activeBots')}
                  value={activeBotsValue}
                  icon={<Bot className="h-[17px] w-[17px]" />}
                  accent="teal"
                />
                <StatCard
                  title={t('avgResponseTime')}
                  value={formatDuration(analytics?.avg_first_response_ms || 0)}
                  description={t('firstResponse')}
                  icon={<Clock className="h-[17px] w-[17px]" />}
                  accent="amber"
                />
              </>
            )}
          </div>

          {/* Main Content Grid */}
          <div className="grid gap-6 lg:grid-cols-2">
            {/* Recent Conversations */}
            <Card className="col-span-1">
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <MessageSquare className="h-5 w-5 text-primary" />
                  {t('recentConversations')}
                </CardTitle>
                <CardDescription>
                  {t('latestOpenConversations')}
                </CardDescription>
              </CardHeader>
              <CardContent>
                {conversationsLoading ? (
                  <ScrollArea className="h-[320px] pr-4">
                    <div className="space-y-3">
                      {[1, 2, 3, 4, 5].map((i) => (
                        <div key={i} className="flex items-center gap-3 p-3">
                          <Skeleton className="h-8 w-8 rounded-full" />
                          <div className="flex-1 space-y-2">
                            <Skeleton className="h-4 w-32" />
                            <Skeleton className="h-3 w-48" />
                          </div>
                        </div>
                      ))}
                    </div>
                  </ScrollArea>
                ) : conversations?.data?.length ? (
                  <ScrollArea className="h-[320px] pr-4">
                    <div className="space-y-1">
                      {conversations.data.map((conv) => (
                        <ConversationItem key={conv.id} conversation={conv} />
                      ))}
                    </div>
                  </ScrollArea>
                ) : (
                  <div className="py-8 text-center text-muted-foreground">
                    <MessageSquare className="mx-auto h-8 w-8 opacity-50" />
                    <p className="mt-2 text-sm">{t('noOpenConversations')}</p>
                  </div>
                )}
              </CardContent>
            </Card>

            {/* Channel Status */}
            <Card className="col-span-1">
              <CardHeader>
                <CardTitle className="flex items-center gap-2">
                  <Radio className="h-5 w-5 text-primary" />
                  {t('channelStatus')}
                </CardTitle>
                <CardDescription>
                  {t('activeChannels')} ({channels.length})
                </CardDescription>
              </CardHeader>
              <CardContent>
                {channelsLoading ? (
                  <ScrollArea className="h-[320px] pr-4">
                    <div className="space-y-4">
                      {[1, 2, 3].map((i) => (
                        <div key={i} className="flex items-center justify-between">
                          <div className="flex items-center gap-3">
                            <Skeleton className="h-10 w-10 rounded-lg" />
                            <div className="space-y-2">
                              <Skeleton className="h-4 w-24" />
                              <Skeleton className="h-3 w-32" />
                            </div>
                          </div>
                          <Skeleton className="h-6 w-16" />
                        </div>
                      ))}
                    </div>
                  </ScrollArea>
                ) : channels.length > 0 ? (
                  <ScrollArea className="h-[320px] pr-4">
                    <div className="space-y-4">
                      {channels.map((channel) => {
                        const typeConfig = channelTypeConfig[channel.type] || channelTypeConfig.webchat
                        return (
                          <div key={channel.id} className="flex items-center justify-between gap-3">
                            <div className="flex min-w-0 items-center gap-3">
                              <div className={cn(
                                'flex h-10 w-10 shrink-0 items-center justify-center rounded-lg',
                                typeConfig.bgColor
                              )}>
                                <MessageSquare className={cn('h-5 w-5', typeConfig.color)} />
                              </div>
                              <div className="min-w-0">
                                <p className="truncate text-sm font-medium">{channel.name}</p>
                                <p className="truncate text-xs text-muted-foreground capitalize">
                                  {channel.type.replace('_', ' ')}
                                </p>
                              </div>
                            </div>
                            <div className="shrink-0">
                              <ChannelConnectionStatusBadge connectionStatus={channel.connection_status} />
                            </div>
                          </div>
                        )
                      })}
                    </div>
                  </ScrollArea>
                ) : (
                  <div className="py-6 text-center text-muted-foreground">
                    <Radio className="mx-auto h-8 w-8 opacity-50" />
                    <p className="mt-2 text-sm">{t('noChannelsConfigured')}</p>
                  </div>
                )}
              </CardContent>
            </Card>
          </div>

          {/* Terminal-style activity log */}
          <Card variant="terminal">
            <CardHeader>
              <CardTitle className="font-mono text-sm text-primary">
                {'>'} {t('systemLog')}
              </CardTitle>
            </CardHeader>
            <CardContent>
              <div className="font-mono text-xs text-muted-foreground space-y-1">
                <p>
                  <span className="text-terminal-green">[INFO]</span>{' '}
                  <span className="text-muted-foreground/70">{new Date().toISOString()}</span>{' '}
                  {t('dashboardLoaded')}
                </p>
                <p>
                  <span className="text-terminal-cyan">[CONN]</span>{' '}
                  <span className="text-muted-foreground/70">{new Date().toISOString()}</span>{' '}
                  {t('websocketConnected')}
                </p>
                <p>
                  <span className="text-terminal-yellow">[SYNC]</span>{' '}
                  <span className="text-muted-foreground/70">{new Date().toISOString()}</span>{' '}
                  {t('syncingConversations')}
                </p>
              </div>
            </CardContent>
          </Card>
        </div>
      </ScrollArea>
    </div>
  )
}
