part of '../main.dart';

class MiniAppScreen extends StatefulWidget {
  const MiniAppScreen({super.key, required this.title, this.profile});

  final String title;
  final UserProfile? profile;

  @override
  State<MiniAppScreen> createState() => _MiniAppScreenState();
}

class _MiniAppScreenState extends State<MiniAppScreen> {
  String _payLocalRail = 'PAYBILL';
  final _sourceController = TextEditingController();
  final _destinationController = TextEditingController();
  final _businessNumberController = TextEditingController();
  final _accountNumberController = TextEditingController();
  final _amountController = TextEditingController();

  @override
  void dispose() {
    _sourceController.dispose();
    _destinationController.dispose();
    _businessNumberController.dispose();
    _accountNumberController.dispose();
    _amountController.dispose();
    super.dispose();
  }

  @override
  Widget build(BuildContext context) {
    final app = miniApps.firstWhere(
      (item) => item.title == widget.title,
      orElse: () => MiniApp(
        title: widget.title,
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
          app.title == 'Pay Local'
              ? _PayLocalForm(
                  rail: _payLocalRail,
                  profile: widget.profile,
                  destinationController: _destinationController,
                  businessNumberController: _businessNumberController,
                  accountNumberController: _accountNumberController,
                  amountController: _amountController,
                  onRailChanged: (value) {
                    setState(() {
                      _payLocalRail = value;
                      _destinationController.clear();
                      _businessNumberController.clear();
                      _accountNumberController.clear();
                    });
                  },
                  onPreview: _previewPayLocal,
                )
              : _GenericMiniAppForm(
                  sourceLabel: _sourceLabel(app.title),
                  destinationLabel: _destinationLabel(app.title),
                  sourceController: _sourceController,
                  destinationController: _destinationController,
                  amountController: _amountController,
                  onPreview: _previewGeneric,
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

  void _previewGeneric() {
    ScaffoldMessenger.of(context).showSnackBar(
      const SnackBar(
        content: Text('Cost preview ready.'),
        behavior: SnackBarBehavior.floating,
      ),
    );
  }

  void _previewPayLocal() {
    final amount = _amountController.text.trim();
    final accountNumber = widget.profile?.accountNumber.trim() ?? '';
    final hasDestination = _payLocalRail == 'PAYBILL'
        ? _businessNumberController.text.trim().isNotEmpty &&
              _accountNumberController.text.trim().isNotEmpty
        : _destinationController.text.trim().isNotEmpty;

    if (accountNumber.isEmpty) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text(
            'Complete KYC to receive your official NylePay account first.',
          ),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    if (amount.isEmpty || !hasDestination) {
      ScaffoldMessenger.of(context).showSnackBar(
        const SnackBar(
          content: Text('Fill in the payment details first.'),
          behavior: SnackBarBehavior.floating,
        ),
      );
      return;
    }

    ScaffoldMessenger.of(context).showSnackBar(
      SnackBar(
        content: Text('${_railLabel(_payLocalRail)} preview ready.'),
        behavior: SnackBarBehavior.floating,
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

class _GenericMiniAppForm extends StatelessWidget {
  const _GenericMiniAppForm({
    required this.sourceLabel,
    required this.destinationLabel,
    required this.sourceController,
    required this.destinationController,
    required this.amountController,
    required this.onPreview,
  });

  final String sourceLabel;
  final String destinationLabel;
  final TextEditingController sourceController;
  final TextEditingController destinationController;
  final TextEditingController amountController;
  final VoidCallback onPreview;

  @override
  Widget build(BuildContext context) {
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'Transfer details',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 14),
          NyleTextField(
            controller: sourceController,
            label: sourceLabel,
            icon: Icons.input,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: destinationController,
            label: destinationLabel,
            icon: Icons.outbox_outlined,
          ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 16),
          _PreviewButton(onPressed: onPreview),
        ],
      ),
    );
  }
}

class _PayLocalForm extends StatelessWidget {
  const _PayLocalForm({
    required this.rail,
    required this.profile,
    required this.destinationController,
    required this.businessNumberController,
    required this.accountNumberController,
    required this.amountController,
    required this.onRailChanged,
    required this.onPreview,
  });

  final String rail;
  final UserProfile? profile;
  final TextEditingController destinationController;
  final TextEditingController businessNumberController;
  final TextEditingController accountNumberController;
  final TextEditingController amountController;
  final ValueChanged<String> onRailChanged;
  final VoidCallback onPreview;

  @override
  Widget build(BuildContext context) {
    final isPaybill = rail == 'PAYBILL';
    return NyleCard(
      child: Column(
        crossAxisAlignment: CrossAxisAlignment.start,
        children: [
          const Text(
            'Pay Local',
            style: TextStyle(fontSize: 18, fontWeight: FontWeight.w800),
          ),
          const SizedBox(height: 14),
          _NyleAccountSource(profile: profile),
          const SizedBox(height: 12),
          _NyleDropdownField(
            value: rail,
            label: 'Pay to',
            icon: Icons.local_atm_outlined,
            items: const [
              DropdownMenuItem(value: 'PAYBILL', child: Text('M-Pesa Paybill')),
              DropdownMenuItem(value: 'TILL', child: Text('M-Pesa Till')),
              DropdownMenuItem(
                value: 'POCHI',
                child: Text('Pochi la Biashara'),
              ),
              DropdownMenuItem(
                value: 'SEND_MONEY',
                child: Text('Send to M-Pesa'),
              ),
            ],
            onChanged: onRailChanged,
          ),
          const SizedBox(height: 12),
          if (isPaybill) ...[
            NyleTextField(
              controller: businessNumberController,
              label: 'Business number',
              icon: Icons.storefront_outlined,
              keyboardType: TextInputType.number,
            ),
            const SizedBox(height: 12),
            NyleTextField(
              controller: accountNumberController,
              label: 'Account number',
              icon: Icons.confirmation_number_outlined,
            ),
          ] else
            NyleTextField(
              controller: destinationController,
              label: _destinationHint(rail),
              icon: _destinationIcon(rail),
              keyboardType: TextInputType.phone,
            ),
          const SizedBox(height: 12),
          NyleTextField(
            controller: amountController,
            label: 'Amount',
            icon: Icons.payments_outlined,
            keyboardType: TextInputType.number,
          ),
          const SizedBox(height: 16),
          _PreviewButton(onPressed: onPreview),
        ],
      ),
    );
  }

  String _destinationHint(String rail) {
    return switch (rail) {
      'TILL' => 'Till number',
      'POCHI' => 'Pochi phone number',
      'SEND_MONEY' => 'Recipient phone number',
      _ => 'Destination',
    };
  }

  IconData _destinationIcon(String rail) {
    return switch (rail) {
      'TILL' => Icons.point_of_sale_outlined,
      'POCHI' => Icons.store_mall_directory_outlined,
      'SEND_MONEY' => Icons.person_outline,
      _ => Icons.outbox_outlined,
    };
  }
}

class _NyleAccountSource extends StatelessWidget {
  const _NyleAccountSource({required this.profile});

  final UserProfile? profile;

  @override
  Widget build(BuildContext context) {
    final accountNumber = profile?.accountNumber.trim() ?? '';
    final displayValue = accountNumber.isEmpty
        ? 'Official account pending KYC'
        : accountNumber;

    return Container(
      width: double.infinity,
      padding: const EdgeInsets.all(14),
      decoration: BoxDecoration(
        color: NyleColors.field,
        borderRadius: BorderRadius.circular(10),
        border: Border.all(color: NyleColors.border),
      ),
      child: Row(
        children: [
          const Icon(
            Icons.account_balance_wallet_outlined,
            color: NyleColors.blue,
          ),
          const SizedBox(width: 12),
          Expanded(
            child: Column(
              crossAxisAlignment: CrossAxisAlignment.start,
              children: [
                const Text(
                  'Pay from NylePay account',
                  style: TextStyle(
                    color: NyleColors.slate,
                    fontSize: 12,
                    fontWeight: FontWeight.w700,
                  ),
                ),
                const SizedBox(height: 3),
                Text(
                  displayValue,
                  style: const TextStyle(
                    color: NyleColors.ink,
                    fontSize: 15,
                    fontWeight: FontWeight.w900,
                  ),
                ),
              ],
            ),
          ),
        ],
      ),
    );
  }
}

class _NyleDropdownField extends StatelessWidget {
  const _NyleDropdownField({
    required this.value,
    required this.label,
    required this.icon,
    required this.items,
    required this.onChanged,
  });

  final String value;
  final String label;
  final IconData icon;
  final List<DropdownMenuItem<String>> items;
  final ValueChanged<String> onChanged;

  @override
  Widget build(BuildContext context) {
    return DropdownButtonFormField<String>(
      initialValue: value,
      items: items,
      onChanged: (value) {
        if (value != null) onChanged(value);
      },
      decoration: InputDecoration(
        hintText: label,
        prefixIcon: Icon(icon),
        filled: true,
        fillColor: NyleColors.field,
        border: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        enabledBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.border),
        ),
        focusedBorder: OutlineInputBorder(
          borderRadius: BorderRadius.circular(10),
          borderSide: const BorderSide(color: NyleColors.blue, width: 1.5),
        ),
      ),
    );
  }
}

class _PreviewButton extends StatelessWidget {
  const _PreviewButton({required this.onPressed});

  final VoidCallback onPressed;

  @override
  Widget build(BuildContext context) {
    return SizedBox(
      width: double.infinity,
      child: FilledButton.icon(
        onPressed: onPressed,
        icon: const Icon(Icons.payments_outlined),
        label: const Text('Preview cost'),
      ),
    );
  }
}

String _railLabel(String rail) {
  return switch (rail) {
    'PAYBILL' => 'Paybill',
    'TILL' => 'Till',
    'POCHI' => 'Pochi',
    'SEND_MONEY' => 'M-Pesa',
    _ => 'Payment',
  };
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
