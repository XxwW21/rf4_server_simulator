import { t } from './i18n.js';
// 后端动作代码 → 管理员看得懂的中文。
export const AUDIT_LABELS = {
  login: t('admin.labels.login'), tunable: t('admin.labels.update'), player_update: t('admin.labels.update_2'), grant_item: t('admin.labels.t53'), item_delete: t('admin.labels.delete'),
  keepnet_add: t('admin.labels.t55'), keepnet_delete: t('admin.labels.t56'), mail_send: t('admin.labels.mail'), mail_delete: t('admin.labels.delete_2'),
  skill_points: t('admin.labels.update_3'), skill_proficiency: t('admin.labels.update_4'), kick: t('admin.labels.t61'), ban: t('admin.labels.t62'),
  happy_hour_reset: t('admin.happy_hour.reset_audit'),
  delete_player: t('admin.players.delete_profile'), delete_player_done: t('admin.audit.delete_player_done'),
  shop_override: t('admin.labels.update_5'), shop_override_reset: t('admin.labels.t64'), fish_config: t('admin.labels.update_6'), fish_config_reset: t('admin.labels.waters'),
  fish_zone_save: t('admin.labels.save'), fish_zone_delete: t('admin.labels.delete_3'), bite_mode: t('admin.labels.switch'), spawn_mode: t('admin.labels.switch_2'),
  hook_profile: t('admin.labels.t71'), bait_rule_save: t('admin.labels.update_7'), bait_rule_reset: t('admin.labels.bait'), skill_gain_mode: t('admin.labels.switch_3'),
};
export const auditLabel = (a) => AUDIT_LABELS[a] || a || '—';
