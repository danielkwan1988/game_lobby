export interface Friend { id: number; nickname: string; username: string; avatar: string; remark: string }
export interface MessageRow { id: number; senderId: number | null; senderName: string; senderAvatar: string; type: string; subject: string; content: string; status: string; direction: string; createdAt: string; actionStatus: string; data: { invitationId?: string; roomId?: string; userId?: number; gameId?: string } }
export const messageTypes = [
  ['system', '系统消息', 'System'], ['friend_message', '好友消息', 'Friend message'], ['friend_request', '好友申请', 'Friend request'], ['friend_removed', '好友删除', 'Friend removed'], ['room_invitation', '邀请游戏', 'Game invitation'], ['game_submission', '游戏上架提交', 'Game submission'], ['game_approved', '游戏上架通过', 'Game approved'], ['developer_apply', '开发者申请', 'Developer application'], ['general', '其他', 'Other'],
]
export function messageTypeLabel(type: string, locale: string) { const row = messageTypes.find(r => r[0] === type); return row ? row[locale === 'en' ? 2 : 1] : locale === 'en' ? 'Other' : '其他' }
