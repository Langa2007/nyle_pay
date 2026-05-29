part of '../main.dart';

const miniApps = [
  MiniApp(
    title: 'Move Money',
    subtitle: 'Send from NylePay to supported bank accounts',
    icon: Icons.route_outlined,
    color: NyleColors.blue,
    assetIcon: PaymentIcons.bank,
  ),
  MiniApp(
    title: 'NylePay Pay',
    subtitle: 'Pay subscriptions and online merchants from wallet',
    icon: Icons.payments_outlined,
    color: Color(0xFF7C3AED),
  ),
  MiniApp(
    title: 'Cards',
    subtitle: 'Use supported Visa and Mastercard rails',
    icon: Icons.credit_card_outlined,
    color: Color(0xFF1E40AF),
    assetIcon: PaymentIcons.visa,
  ),
  MiniApp(
    title: 'Top Up',
    subtitle: 'Fund wallet from M-Pesa, card, bank, or PayPal',
    icon: Icons.add_card_outlined,
    color: NyleColors.teal,
  ),
  MiniApp(
    title: 'Pay Local',
    subtitle: 'Till, Paybill, Pochi, and send money',
    icon: Icons.storefront_outlined,
    color: NyleColors.amber,
  ),
  MiniApp(
    title: 'PayPal',
    subtitle: 'Send from NylePay wallet to a PayPal account',
    icon: Icons.alternate_email_outlined,
    color: Color(0xFF7C3AED),
    assetIcon: PaymentIcons.paypal,
  ),
  MiniApp(
    title: 'Cash Out Crypto',
    subtitle: 'Turn supported crypto into useful local money',
    icon: Icons.currency_bitcoin,
    color: Color(0xFF0891B2),
  ),
  MiniApp(
    title: 'Activity',
    subtitle: 'Transfers, receipts, and reversals',
    icon: Icons.receipt_long_outlined,
    color: Color(0xFF475569),
  ),
  MiniApp(
    title: 'Recipients',
    subtitle: 'Saved numbers, accounts, tills, and paybills',
    icon: Icons.contacts_outlined,
    color: Color(0xFF16A34A),
  ),
];

const sampleActivities = [
  Activity(
    title: 'M-Pesa top up',
    subtitle: 'Completed today at 09:42',
    amount: '+KES 8,500',
    icon: Icons.add_card_outlined,
    color: NyleColors.teal,
  ),
  Activity(
    title: 'Paybill payment',
    subtitle: 'Kenya Power account 371982',
    amount: '-KES 1,250',
    icon: Icons.storefront_outlined,
    color: NyleColors.amber,
  ),
  Activity(
    title: 'Wallet to bank',
    subtitle: 'PesaLink transfer completed',
    amount: '-KES 12,000',
    icon: Icons.account_balance_outlined,
    color: NyleColors.blue,
  ),
];
