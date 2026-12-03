part of '../main.dart';

class AppSidebar extends StatelessWidget {
  const AppSidebar({
    super.key,
    required this.profile,
    required this.pinVerifier,
    required this.biometricsEnabled,
    required this.onLock,
  });

  final UserProfile profile;
  final LocalPinVerifier pinVerifier;
  final bool biometricsEnabled;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    return Drawer(
      backgroundColor: Colors.white,
      child: SafeArea(
        child: Column(
          children: [
            Padding(
              padding: const EdgeInsets.all(18),
              child: Row(
                children: [
                  CircleAvatar(
                    backgroundColor: NyleColors.blue,
                    child: Text(
                      profile.initials,
                      style: const TextStyle(
                        color: Colors.white,
                        fontWeight: FontWeight.w800,
                      ),
                    ),
                  ),
                  const SizedBox(width: 12),
                  Expanded(
                    child: Column(
                      crossAxisAlignment: CrossAxisAlignment.start,
                      children: [
                        Text(
                          profile.name,
                          maxLines: 1,
                          overflow: TextOverflow.ellipsis,
                          style: const TextStyle(fontWeight: FontWeight.w800),
                        ),
                        Text(
                          profile.maskedAccountNumber,
                          style: const TextStyle(
                            color: NyleColors.slate,
                            fontSize: 12,
                          ),
                        ),
                      ],
                    ),
                  ),
                ],
              ),
            ),
            const Divider(height: 1),
            Expanded(
              child: ListView(
                padding: const EdgeInsets.symmetric(vertical: 10),
                children: [
                  const Padding(
                    padding: EdgeInsets.fromLTRB(18, 10, 18, 8),
                    child: Text(
                      'ROUTING MINI APPS',
                      style: TextStyle(
                        color: NyleColors.muted,
                        fontSize: 11,
                        fontWeight: FontWeight.w900,
                        letterSpacing: 0.7,
                      ),
                    ),
                  ),
                  ...miniApps.map(
                    (app) => ListTile(
                      leading: CircleAvatar(
                        radius: 18,
                        backgroundColor: app.color.withValues(alpha: 0.10),
                        child: Icon(app.icon, color: app.color, size: 19),
                      ),
                      title: Text(
                        app.title,
                        style: const TextStyle(fontWeight: FontWeight.w700),
                      ),
                      subtitle: Text(app.subtitle),
                      onTap: () {
                        Navigator.of(context).pop();
                        _openMiniApp(
                          context,
                          app.title,
                          profile: profile,
                          pinVerifier: pinVerifier,
                          biometricsEnabled: biometricsEnabled,
                        );
                      },
                    ),
                  ),
                  const Divider(),
                  ListTile(
                    leading: const Icon(Icons.help_outline),
                    title: const Text('Support'),
                    subtitle: const Text('Help, limits, and payment issues'),
                    onTap: () {
                      Navigator.of(context).pop();
                      _openMiniApp(
                        context,
                        'Support',
                        profile: profile,
                        pinVerifier: pinVerifier,
                        biometricsEnabled: biometricsEnabled,
                      );
                    },
                  ),
                ],
              ),
            ),
            Padding(
              padding: const EdgeInsets.all(14),
              child: OutlinedButton.icon(
                onPressed: () {
                  Navigator.of(context).pop();
                  onLock();
                },
                icon: const Icon(Icons.lock_outline),
                label: const Text('Lock app'),
              ),
            ),
          ],
        ),
      ),
    );
  }
}
