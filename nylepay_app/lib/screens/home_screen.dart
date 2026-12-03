part of '../main.dart';

class HomeScreen extends StatelessWidget {
  const HomeScreen({
    super.key,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(18, 8, 18, 24),
      children: [
        Text(
          'Hi ${profile.firstName}',
          style: const TextStyle(fontSize: 24, fontWeight: FontWeight.w800),
        ),
        const SizedBox(height: 4),
        const Text(
          'Move money between M-Pesa, Airtel Money, banks, and your wallet.',
          style: TextStyle(color: NyleColors.slate),
        ),
        const SizedBox(height: 18),
        BalanceCard(profile: profile),
        const SizedBox(height: 16),
        QuickActions(
          profile: profile,
          pinVerifier: pinVerifier,
          biometricsEnabled: biometricsEnabled,
        ),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Mini apps', action: 'All in menu'),
        const SizedBox(height: 10),
        MiniAppGrid(
          apps: miniApps.take(6).toList(),
          profile: profile,
          pinVerifier: pinVerifier,
          biometricsEnabled: biometricsEnabled,
        ),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Transfer in progress', action: 'Track'),
        const SizedBox(height: 10),
        const RouteStatusCard(),
        const SizedBox(height: 18),
        const SectionTitle(title: 'Recent activity', action: 'View all'),
        const SizedBox(height: 10),
        ...sampleActivities.map((activity) => ActivityTile(activity: activity)),
      ],
    );
  }
}

class BalanceCard extends StatelessWidget {
  const BalanceCard({super.key, required this.profile});

  final UserProfile profile;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(18),
      decoration: BoxDecoration(
        color: NyleColors.ink,
        borderRadius: BorderRadius.circular(14),
        boxShadow: const [
          BoxShadow(
            color: Color(0x1F0F172A),
            blurRadius: 26,
            offset: Offset(0, 16),
          ),
        ],
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: [
              const Text(
                'Available balance',
                style: TextStyle(color: Colors.white70, fontSize: 13),
              ),
              const Spacer(),
              StatusPill(
                label: 'Verified',
                icon: Icons.verified_user_outlined,
                color: NyleColors.teal,
                foreground: Colors.white,
              ),
            ],
          ),
          const SizedBox(height: 12),
          const Text(
            'KES 42,850.00',
            style: TextStyle(
              color: Colors.white,
              fontSize: 34,
              fontWeight: FontWeight.w900,
              letterSpacing: -0.4,
            ),
          ),
          const SizedBox(height: 18),
          Row(
            children: [
              Expanded(
                child: _BalanceMeta(
                  label: 'NylePay account',
                  value: profile.maskedAccountNumber,
                ),
              ),
              const SizedBox(width: 12),
              const Expanded(
                child: _BalanceMeta(label: 'USD wallet', value: '\$118.20'),
              ),
            ],
          ),
        ],
      ),
    );
  }
}

class _BalanceMeta extends StatelessWidget {
  const _BalanceMeta({required this.label, required this.value});

  final String label;
  final String value;

  @override
  Widget build(BuildContext context) {
    return Container(
      padding: const EdgeInsets.all(12),
      decoration: BoxDecoration(
        color: Colors.white.withValues(alpha: 0.08),
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: Colors.white.withValues(alpha: 0.10)),
      ),
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Text(
            label,
            style: const TextStyle(color: Colors.white60, fontSize: 11),
          ),
          const SizedBox(height: 5),
          Text(
            value,
            style: const TextStyle(
              color: Colors.white,
              fontWeight: FontWeight.w800,
              fontSize: 14,
            ),
          ),
        ],
      ),
    );
  }
}

class QuickActions extends StatelessWidget {
  const QuickActions({
    super.key,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;

  @override
  Widget build(BuildContext context) {
    final actions = [
      _Action('Top up', Icons.add_card_outlined, const Color(0xFF2563EB)),
      _Action('Send', Icons.near_me_outlined, const Color(0xFF0D9488)),
      _Action('Pay', Icons.storefront_outlined, const Color(0xFFD97706)),
      _Action('NylePay Pay', Icons.payments_outlined, const Color(0xFF7C3AED)),
    ];
    return Row(
      children: actions
          .map(
            (action) => Expanded(
              child: Padding(
                padding: const EdgeInsets.symmetric(horizontal: 4),
                child: InkWell(
                  borderRadius: BorderRadius.circular(12),
                  onTap: () => _openMiniApp(
                    context,
                    _miniAppTitleForAction(action.label),
                    profile: profile,
                    pinVerifier: pinVerifier,
                    biometricsEnabled: biometricsEnabled,
                  ),
                  child: Container(
                    height: 86,
                    padding: const EdgeInsets.all(10),
                    decoration: BoxDecoration(
                      color: Colors.white,
                      borderRadius: BorderRadius.circular(12),
                      border: Border.all(color: NyleColors.border),
                    ),
                    child: Column(
                      mainAxisAlignment: MainAxisAlignment.center,
                      children: [
                        Icon(action.icon, color: action.color),
                        const SizedBox(height: 8),
                        FittedBox(
                          child: Text(
                            action.label,
                            style: const TextStyle(fontWeight: FontWeight.w700),
                          ),
                        ),
                      ],
                    ),
                  ),
                ),
              ),
            ),
          )
          .toList(),
    );
  }
}

String _miniAppTitleForAction(String label) {
  return switch (label) {
    'Pay' => 'Pay Local',
    'Top up' => 'Top Up',
    _ => label,
  };
}

class MiniAppGrid extends StatelessWidget {
  const MiniAppGrid({
    super.key,
    required this.apps,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final List<MiniApp> apps;
  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;

  @override
  Widget build(BuildContext context) {
    return LayoutBuilder(
      builder: (context, constraints) {
        final crossAxisCount = constraints.maxWidth > 560 ? 3 : 2;
        return GridView.builder(
          shrinkWrap: true,
          physics: const NeverScrollableScrollPhysics(),
          itemCount: apps.length,
          gridDelegate: SliverGridDelegateWithFixedCrossAxisCount(
            crossAxisCount: crossAxisCount,
            mainAxisSpacing: 10,
            crossAxisSpacing: 10,
            childAspectRatio: 1.2,
          ),
          itemBuilder: (context, index) {
            final app = apps[index];
            return MiniAppCard(
              app: app,
              profile: profile,
              pinVerifier: pinVerifier,
              biometricsEnabled: biometricsEnabled,
            );
          },
        );
      },
    );
  }
}

class MiniAppCard extends StatelessWidget {
  const MiniAppCard({
    super.key,
    required this.app,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
  });

  final MiniApp app;
  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;

  @override
  Widget build(BuildContext context) {
    return InkWell(
      borderRadius: BorderRadius.circular(12),
      onTap: () => _openMiniApp(
        context,
        app.title,
        profile: profile,
        pinVerifier: pinVerifier,
        biometricsEnabled: biometricsEnabled,
      ),
      child: Container(
        padding: const EdgeInsets.all(14),
        decoration: BoxDecoration(
          color: Colors.white,
          borderRadius: BorderRadius.circular(12),
          border: Border.all(color: NyleColors.border),
        ),
        child: Column(
          crossAxisAlignment: CrossAxisAlignment.start,
          children: [
            Container(
              width: 38,
              height: 38,
              decoration: BoxDecoration(
                color: app.color.withValues(alpha: 0.10),
                borderRadius: BorderRadius.circular(10),
              ),
              child: app.assetIcon == null
                  ? Icon(app.icon, color: app.color, size: 21)
                  : Center(
                      child: PaymentMethodMark(
                        asset: app.assetIcon!,
                        size: 24,
                        semanticsLabel: app.title,
                      ),
                    ),
            ),
            const Spacer(),
            Text(
              app.title,
              maxLines: 1,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(fontSize: 15, fontWeight: FontWeight.w800),
            ),
            const SizedBox(height: 4),
            Text(
              app.subtitle,
              maxLines: 2,
              overflow: TextOverflow.ellipsis,
              style: const TextStyle(
                color: NyleColors.slate,
                fontSize: 12,
                height: 1.25,
              ),
            ),
          ],
        ),
      ),
    );
  }
}

class RouteStatusCard extends StatelessWidget {
  const RouteStatusCard({super.key});

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          Row(
            children: const [
              StatusPill(
                label: 'Processing',
                icon: Icons.sync,
                color: NyleColors.amber,
              ),
              Spacer(),
              Text(
                'RT-KE-2041',
                style: TextStyle(
                  color: NyleColors.muted,
                  fontWeight: FontWeight.w700,
                  fontSize: 12,
                ),
              ),
            ],
          ),
          const SizedBox(height: 14),
          const Text(
            'USDT to M-Pesa',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 4),
          const Text(
            'KES 18,420 expected to arrive after payment confirmation.',
            style: TextStyle(color: NyleColors.slate, height: 1.45),
          ),
          const SizedBox(height: 16),
          const RouteTimeline(),
        ],
      ),
    );
  }
}

class RouteTimeline extends StatelessWidget {
  const RouteTimeline({super.key});

  @override
  Widget build(BuildContext context) {
    final steps = [
      ('Checked', true),
      ('Debited', true),
      ('Provider', true),
      ('Settled', false),
    ];
    return Row(
      children: [
        for (var i = 0; i < steps.length; i++) ...[
          Expanded(
            child: Column(
              children: [
                Container(
                  width: 22,
                  height: 22,
                  decoration: BoxDecoration(
                    color: steps[i].$2 ? NyleColors.blue : NyleColors.border,
                    shape: BoxShape.circle,
                  ),
                  child: steps[i].$2
                      ? const Icon(Icons.check, color: Colors.white, size: 14)
                      : null,
                ),
                const SizedBox(height: 6),
                FittedBox(
                  child: Text(
                    steps[i].$1,
                    style: TextStyle(
                      color: steps[i].$2 ? NyleColors.ink : NyleColors.muted,
                      fontSize: 11,
                      fontWeight: FontWeight.w700,
                    ),
                  ),
                ),
              ],
            ),
          ),
          if (i != steps.length - 1)
            Expanded(
              child: Container(
                height: 2,
                margin: const EdgeInsets.only(bottom: 24),
                color: steps[i].$2 ? NyleColors.blue : NyleColors.border,
              ),
            ),
        ],
      ],
    );
  }
}

class ActivityTile extends StatelessWidget {
  const ActivityTile({super.key, required this.activity});

  final Activity activity;

  @override
  Widget build(BuildContext context) {
    return Container(
      margin: const EdgeInsets.only(bottom: 10),
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: Colors.white,
        borderRadius: BorderRadius.circular(12),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          CircleAvatar(
            backgroundColor: activity.color.withValues(alpha: 0.10),
            child: Icon(activity.icon, color: activity.color, size: 20),
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  activity.title,
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 3),
                Text(
                  activity.subtitle,
                  style: const TextStyle(color: NyleColors.slate, fontSize: 12),
                ),
              ],
            ),
          ),
          const SizedBox(width: 8),
          Text(
            activity.amount,
            style: const TextStyle(fontWeight: FontWeight.w800),
          ),
        ],
      ),
    );
  }
}
