part of '../main.dart';

class ProfileScreen extends StatelessWidget {
  const ProfileScreen({super.key, required this.profile, required this.onLock});

  final UserProfile profile;
  final VoidCallback onLock;

  @override
  Widget build(BuildContext context) {
    return ListView(
      padding: const EdgeInsets.fromLTRB(18, 8, 18, 24),
      children: [
        NyleCard(
          child: Row(
            children: [
              CircleAvatar(
                radius: 30,
                backgroundColor: NyleColors.blue,
                child: Text(
                  profile.initials,
                  style: const TextStyle(
                    color: Colors.white,
                    fontWeight: FontWeight.w900,
                    fontSize: 20,
                  ),
                ),
              ),
              const SizedBox(width: 14),
              Expanded(
                child: Column(
                  crossAxisAlignment: CrossAxisAlignment.start,
                  children: [
                    Text(
                      profile.name,
                      style: const TextStyle(
                        fontSize: 18,
                        fontWeight: FontWeight.w800,
                      ),
                    ),
                    const SizedBox(height: 4),
                    Text(
                      profile.maskedAccountNumber,
                      style: const TextStyle(
                        color: NyleColors.slate,
                        fontWeight: FontWeight.w700,
                      ),
                    ),
                  ],
                ),
              ),
              IconButton(
                tooltip: 'Lock app',
                onPressed: onLock,
                icon: const Icon(Icons.lock_outline),
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            children: [
              ProfileRow(
                icon: Icons.verified_user_outlined,
                title: 'Verification',
                value: profile.kycLevel,
                color: NyleColors.teal,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.phone_iphone,
                title: 'Phone',
                value: profile.phone,
                color: NyleColors.blue,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.mail_outline,
                title: 'Email',
                value: profile.email,
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: [
              const Text(
                'Security',
                style: TextStyle(fontSize: 17, fontWeight: FontWeight.w800),
              ),
              const SizedBox(height: 12),
              ProfileRow(
                icon: Icons.pin_outlined,
                title: '4 digit PIN',
                value: 'Enabled',
                color: NyleColors.blue,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.fingerprint,
                title: 'Fingerprint login',
                value: profile.biometricsEnabled ? 'Enabled' : 'Off',
                color: NyleColors.teal,
              ),
              const Divider(height: 24),
              ProfileRow(
                icon: Icons.security_outlined,
                title: 'Transaction OTP',
                value: 'Required for large or unusual transfers',
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
        const SizedBox(height: 14),
        NyleCard(
          child: Column(
            crossAxisAlignment: CrossAxisAlignment.start,
            children: const [
              Text(
                'Connected accounts',
                style: TextStyle(fontSize: 17, fontWeight: FontWeight.w800),
              ),
              SizedBox(height: 12),
              ProfileRow(
                icon: Icons.account_balance_wallet_outlined,
                title: 'M-Pesa',
                value: 'Ready',
                color: NyleColors.teal,
              ),
              Divider(height: 24),
              ProfileRow(
                icon: Icons.account_balance_outlined,
                title: 'Bank and PesaLink',
                value: 'Add account',
                color: NyleColors.blue,
              ),
              Divider(height: 24),
              ProfileRow(
                icon: Icons.currency_bitcoin,
                title: 'Crypto balances',
                value: 'Verify fully to unlock',
                color: NyleColors.amber,
              ),
            ],
          ),
        ),
      ],
    );
  }
}
