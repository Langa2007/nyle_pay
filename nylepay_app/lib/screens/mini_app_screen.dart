part of '../main.dart';

class MiniAppScreen extends StatelessWidget {
  const MiniAppScreen({super.key, required this.title});

  final String title;

  @override
  Widget build(BuildContext context) {
    final app = miniApps.firstWhere(
      (item) => item.title == title,
      orElse: () => MiniApp(
        title: title,
        subtitle: 'NylePay workflow',
        icon: Icons.apps_outlined,
        color: NyleColors.blue,
      ),
    );

    return Scaffold(
      appBar: AppBar(title: Text(app.title)),
      body: ListView(
        padding: const EdgeInsets.all(18),
        children: [
          Container(
            padding: const EdgeInsets.all(18),
            decoration: BoxDecoration(
              color: app.color,
              borderRadius: BorderRadius.circular(14),
            ),
            child: Row(
              children: [
                Icon(app.icon, color: Colors.white, size: 34),
                const SizedBox(width: 14),
                Expanded(
                  child: Text(
                    app.subtitle,
                    style: const TextStyle(
                      color: Colors.white,
                      fontSize: 18,
                      fontWeight: FontWeight.w800,
                      height: 1.25,
                    ),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 16),
          NyleCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  'Transfer details',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 14),
                NyleTextField(
                  label: _sourceLabel(app.title),
                  icon: Icons.input,
                ),
                const SizedBox(height: 12),
                NyleTextField(
                  label: _destinationLabel(app.title),
                  icon: Icons.outbox_outlined,
                ),
                const SizedBox(height: 12),
                const NyleTextField(
                  label: 'Amount',
                  icon: Icons.payments_outlined,
                  keyboardType: TextInputType.number,
                ),
                const SizedBox(height: 16),
                SizedBox(
                  width: double.infinity,
                  child: FilledButton.icon(
                    onPressed: () {
                      ScaffoldMessenger.of(context).showSnackBar(
                        const SnackBar(
                          content: Text('Cost preview ready.'),
                          behavior: SnackBarBehavior.floating,
                        ),
                      );
                    },
                    icon: const Icon(Icons.payments_outlined),
                    label: const Text('Preview cost'),
                  ),
                ),
              ],
            ),
          ),
          const SizedBox(height: 16),
          const NyleCard(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  'What happens next',
                  style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
                ),
                SizedBox(height: 12),
                BehaviorLine(
                  title: 'Preview first',
                  body:
                      'NylePay shows fee, speed, steps, and final amount before money moves.',
                ),
                BehaviorLine(
                  title: 'Confirm with PIN',
                  body:
                      'The app asks for PIN or fingerprint before sending money.',
                ),
                BehaviorLine(
                  title: 'Track every transfer',
                  body: 'Each transfer gets a timeline from start to arrival.',
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }

  String _sourceLabel(String title) {
    if (title.contains('Top')) return 'Top up from';
    if (title.contains('Pay')) return 'Pay from';
    if (title.contains('Crypto')) return 'Crypto source';
    if (title.contains('Withdraw')) return 'Withdraw from';
    return 'From';
  }

  String _destinationLabel(String title) {
    if (title.contains('Top')) return 'NylePay wallet';
    if (title.contains('Pay')) return 'Till, Paybill, or Pochi details';
    if (title.contains('Crypto')) {
      return 'M-Pesa, Airtel Money, bank, or wallet';
    }
    if (title.contains('Withdraw')) return 'Destination account';
    return 'To';
  }
}

class BehaviorLine extends StatelessWidget {
  const BehaviorLine({super.key, required this.title, required this.body});

  final String title;
  final String body;

  @override
  Widget build(BuildContext context) {
    return Padding(
      padding: const EdgeInsets.only(bottom: 14),
      child: Row(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Icon(Icons.check_circle, color: NyleColors.teal, size: 20),
          const SizedBox(width: 10),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                Text(
                  title,
                  style: const TextStyle(fontWeight: FontWeight.w800),
                ),
                const SizedBox(height: 3),
                Text(body, style: const TextStyle(color: NyleColors.slate)),
              ],
            ),
          ),
        ],
      ),
    );
  }
}
